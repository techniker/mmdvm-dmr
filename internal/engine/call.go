package engine

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/audio"
	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// Recording file format (".ambe"):
//
//	"DMRA" 0x01                    header
//	repeated: uint32 BE offset ms, 27 bytes (3 x 9-byte AMBE frames)
const recMagic = "DMRA\x01"

type activeCall struct {
	rec      *model.Call
	tx       *pttSession // the local transmission this call carries, if any
	streamID uint32
	started  time.Time
	last     time.Time // last burst of this stream
	frames   int
	bits     int
	errs     int
	rssiSum  float64
	rssiN    int
	emb      dmr.EmbeddedDecoder
	ta       dmr.TalkerAlias
	// Privacy (privacy.go): bp is the Basic Privacy key number the voice is
	// decrypted with; muted marks encrypted voice that cannot be decrypted.
	privacy bool
	lc      *dmr.LC // privacy-marked LC waiting for the decision
	pi      bool
	bp      uint8
	ep      *epRx // Enhanced Privacy (ARC4) state, nil = none
	muted   bool
	// restricted mirrors rec.Restricted for the decoder goroutine.
	restricted atomic.Bool

	file   *os.File
	writer *bufio.Writer

	dec     chan [3][9]byte
	decDone chan struct{}
}

func (e *Engine) openRecording(rec *model.Call) (string, *bufio.Writer) {
	rel := filepath.Join(rec.Start.UTC().Format("2006/01/02"), rec.ID+".ambe")
	full := filepath.Join(e.st.RecordingsDir(), rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		e.log.Error("recording dir", "err", err)
		return "", nil
	}
	f, err := os.Create(full)
	if err != nil {
		e.log.Error("recording create", "err", err)
		return "", nil
	}
	w := bufio.NewWriterSize(f, 4096)
	_, _ = w.WriteString(recMagic)
	recFiles.Store(w, f)
	return rel, w
}

// recFiles maps writers to their files so closeWriter can close them.
var recFiles sync.Map

func (e *Engine) removeRecording(rel string) {
	_ = os.Remove(filepath.Join(e.st.RecordingsDir(), rel))
}

func (ac *activeCall) write(at time.Time, ambe [3][9]byte) {
	if ac.writer == nil {
		return
	}
	var hdr [4]byte
	off := at.Sub(ac.started).Milliseconds()
	if off < 0 {
		off = 0
	}
	binary.BigEndian.PutUint32(hdr[:], uint32(off))
	_, _ = ac.writer.Write(hdr[:])
	for i := range ambe {
		_, _ = ac.writer.Write(ambe[i][:])
	}
}

func (ac *activeCall) closeWriter() {
	if ac.writer == nil {
		return
	}
	_ = ac.writer.Flush()
	if f, ok := recFiles.LoadAndDelete(ac.writer); ok {
		file := f.(*os.File)
		_ = file.Sync()
		_ = file.Close()
	}
	ac.writer = nil
}

// startDecoder spins up live decoding for listeners.
func (ac *activeCall) startDecoder(e *Engine, idx int) {
	if ac.dec != nil || !e.voc.Available() {
		return
	}
	sess, err := e.voc.Acquire()
	if err != nil {
		e.log.Warn("no vocoder for live audio", "err", err)
		return
	}
	ac.dec = make(chan [3][9]byte, 32)
	ac.decDone = make(chan struct{})
	flags := uint16(0)
	if ac.rec.Emergency {
		flags |= FrameEmergency
	}
	if ac.rec.Origin == "dispatcher" {
		flags |= FrameDispatcher
	}
	tx := ac.tx
	if tx != nil && tx.announce {
		flags |= FrameAnnouncement
	}
	go func() {
		defer close(ac.decDone)
		defer sess.Release()
		pcm := make([]int16, vocoder.FrameSamples)
		for frames := range ac.dec {
			for i := range frames {
				if err := sess.Decode(frames[i], pcm); err != nil {
					e.log.Warn("vocoder decode", "err", err)
					return
				}
				fl := flags
				if ac.restricted.Load() {
					fl |= FrameRestricted
				}
				e.audio.publish(idx, fl, tx, pcm)
			}
		}
	}()
}

func (ac *activeCall) feed(ambe [3][9]byte) {
	if ac.dec == nil {
		return
	}
	select {
	case ac.dec <- ambe:
	default: // decoder behind: drop rather than block the engine
	}
}

func (ac *activeCall) stopDecoder() {
	if ac.dec == nil {
		return
	}
	close(ac.dec)
	ac.dec = nil
}

// ---- playback ----

// RecordingWAV renders a recording to 8 kHz 16-bit mono WAV (cached next to the .ambe).
func (e *Engine) RecordingWAV(c model.Call) (string, error) {
	if c.AudioPath == "" {
		return "", errors.New("no recording")
	}
	src := filepath.Join(e.st.RecordingsDir(), c.AudioPath)
	dst := src + ".wav"
	if fi, err := os.Stat(dst); err == nil && fi.Size() > 44 {
		return dst, nil
	}
	if !e.voc.Available() {
		return "", errors.New("vocoder not available")
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	r := bufio.NewReader(in)
	magic := make([]byte, len(recMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != recMagic {
		return "", errors.New("bad recording file")
	}
	sess, err := e.voc.Acquire()
	if err != nil {
		return "", err
	}
	defer sess.Release()

	pcm := make([]int16, vocoder.FrameSamples)
	var all []int16
	samples := 0
	writePCM := func(p []int16) {
		all = append(all, p...)
		samples += len(p)
	}
	silence := make([]int16, vocoder.FrameSamples)
	rec := make([]byte, 4+27)
	for {
		if _, err := io.ReadFull(r, rec); err != nil {
			break
		}
		off := int(binary.BigEndian.Uint32(rec[:4]))
		// Re-create gaps (lost bursts) so timing matches the air.
		expected := off * 8
		for samples+vocoder.FrameSamples*3 < expected && samples < 8000*600 {
			writePCM(silence)
		}
		for i := 0; i < 3; i++ {
			var f [9]byte
			copy(f[:], rec[4+9*i:4+9*i+9])
			if err := sess.Decode(f, pcm); err != nil {
				return "", err
			}
			writePCM(pcm)
		}
	}
	audio.LevelSpeech(all)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, audio.EncodeWAV(all), 0o644); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, os.Rename(tmp, dst)
}

// ---- live audio fan-out ----

// AudioListener receives decoded PCM for selected channels.
type AudioListener struct {
	C        chan AudioFrame
	mu       sync.Mutex
	channels map[int]bool
}

// AudioFrame is 20 ms of PCM for one channel.
type AudioFrame struct {
	Idx   int
	Flags uint16
	PCM   [vocoder.FrameSamples]int16
	tx    *pttSession
}

// Frame flags, sent to the browser with every frame.
const (
	FrameEmergency    uint16 = 1 << 0 // emergency call
	FrameDispatcher   uint16 = 1 << 1 // transmitted from this system (PTT or announcement)
	FrameAnnouncement uint16 = 1 << 2 // scheduled or manual announcement
	FrameOwn          uint16 = 1 << 3 // the receiving console's own PTT (set per connection)
	FrameRestricted   uint16 = 1 << 4 // remote monitor call: for administrators only
)

// From reports whether the frame is audio of the given PTT transmission.
func (f *AudioFrame) From(p *PTT) bool { return p != nil && f.tx != nil && f.tx == p.s }

// SetChannels selects which channels the listener hears.
func (l *AudioListener) SetChannels(idx []int) {
	l.mu.Lock()
	l.channels = map[int]bool{}
	for _, i := range idx {
		l.channels[i] = true
	}
	l.mu.Unlock()
}

func (l *AudioListener) wants(idx int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.channels[idx]
}

type audioHub struct {
	mu        sync.Mutex
	listeners map[*AudioListener]bool
}

func newAudioHub() *audioHub { return &audioHub{listeners: map[*AudioListener]bool{}} }

func (h *audioHub) listening(idx int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.listeners {
		if l.wants(idx) {
			return true
		}
	}
	return false
}

func (h *audioHub) publish(idx int, flags uint16, tx *pttSession, pcm []int16) {
	var f AudioFrame
	f.Idx, f.Flags, f.tx = idx, flags, tx
	copy(f.PCM[:], pcm)
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.listeners {
		if l.wants(idx) {
			select {
			case l.C <- f:
			default:
			}
		}
	}
}

// AddListener registers a live audio listener.
func (e *Engine) AddListener() *AudioListener {
	l := &AudioListener{C: make(chan AudioFrame, 64), channels: map[int]bool{}}
	e.audio.mu.Lock()
	e.audio.listeners[l] = true
	e.audio.mu.Unlock()
	return l
}

// RemoveListener unregisters a listener.
func (e *Engine) RemoveListener(l *AudioListener) {
	e.audio.mu.Lock()
	delete(e.audio.listeners, l)
	e.audio.mu.Unlock()
}

// EnsureDecoding starts live decoding on a channel's active call (when a listener joins mid-call).
func (e *Engine) EnsureDecoding(idx int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.chans {
		if c.idx == idx && c.call != nil {
			c.call.startDecoder(e, idx)
		}
	}
}

func fmtID(id uint32) string { return fmt.Sprintf("%d", id) }
