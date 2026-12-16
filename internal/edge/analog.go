package edge

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// Analog radio channel. An FM radio is connected through a sound card
// (ALSA, 8 kHz mono): received audio becomes calls on the "analog"
// channel, encoded with the DMR vocoder so recording, live listening, the
// call log and the console work as for the DMR slots; console voice and
// announcements on that channel are decoded and played to the radio's
// microphone input with push-to-talk on a GPIO.
//
// Squelch: "vox" opens on audio level, "cos" follows the radio's carrier
// output on a GPIO. While the radio transmits, received audio is ignored
// (half duplex).

const analogChannel = "analog:1"

type analogPort struct {
	n   *Node
	cfg AnalogCfg

	online atomic.Bool
	cos    atomic.Bool // carrier from the radio (COS squelch)

	mu       sync.Mutex
	keyed    bool
	keyedAt  time.Time
	txLast   time.Time
	player   *exec.Cmd
	playIn   io.WriteCloser
	txSess   *vocoder.Session
	unkeying bool
}

func (n *Node) startAnalog(ctx context.Context, cfg AnalogCfg) {
	a := &analogPort{n: n, cfg: cfg}
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = "Analog"
	}
	a.setPTT(false)
	n.eng.AddChannel(engine.ChannelSpec{ID: analogChannel, Name: name, Node: n.cfg.Node.Callsign,
		Send: a.send, Online: a.online.Load, Clear: true})
	go a.rxLoop(ctx)
	go a.watch(ctx)
	if cfg.Squelch == "cos" {
		go a.cosLoop(ctx)
	}
	n.log.Info("analog channel started", "device", cfg.Device, "squelch", cfg.Squelch, "pttPin", cfg.PTTPin)
}

func dbGain(db float64) float64 { return math.Pow(10, db/20) }

// ---- receive ----

func (a *analogPort) rxLoop(ctx context.Context) {
	for ctx.Err() == nil {
		err := a.capture(ctx)
		a.online.Store(false)
		if ctx.Err() != nil {
			return
		}
		a.n.log.Warn("analog capture stopped, retrying in 5 s", "device", a.cfg.Device, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *analogPort) capture(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "arecord", "-q", "-D", a.cfg.Device, "-f", "S16_LE", "-r", "8000", "-c", "1", "-t", "raw",
		"--buffer-time=200000")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	a.online.Store(true)
	r := bufio.NewReaderSize(out, 4096)
	buf := make([]byte, vocoder.FrameSamples*2)
	rx := &analogRx{a: a}
	defer rx.end()
	gain := dbGain(a.cfg.RXGain)
	for {
		if _, err := io.ReadFull(r, buf); err != nil {
			if s := strings.TrimSpace(stderr.String()); s != "" {
				return errors.New(s)
			}
			return err
		}
		pcm := make([]int16, vocoder.FrameSamples)
		var sum float64
		for i := range pcm {
			v := float64(int16(binary.LittleEndian.Uint16(buf[i*2:]))) * gain
			v = math.Max(-32768, math.Min(32767, v))
			pcm[i] = int16(v)
			sum += v * v
		}
		level := 10 * math.Log10(sum/float64(len(pcm))/(32768*32768)+1e-12)
		rx.frame(pcm, level)
	}
}

// analogRx turns squelch-gated audio into a DMR-style voice call.
type analogRx struct {
	a        *analogPort
	on       bool
	lastOpen time.Time
	tx       *dmr.VoiceTx
	sess     *vocoder.Session
	stream   uint32
	pend     [][]int16
}

func (r *analogRx) frame(pcm []int16, level float64) {
	a := r.a
	now := time.Now()
	if a.isKeyed() { // half duplex: our own transmission
		r.end()
		return
	}
	open := level > a.cfg.VoxLevel
	if a.cfg.Squelch == "cos" {
		open = a.cos.Load()
	}
	if open {
		r.lastOpen = now
	}
	hang := time.Duration(max(a.cfg.HangMs, 100)) * time.Millisecond
	active := open || r.on && now.Sub(r.lastOpen) < hang
	switch {
	case active && !r.on:
		r.start()
	case !active && r.on:
		r.end()
		return
	}
	if !r.on {
		return
	}
	r.pend = append(r.pend, pcm)
	if len(r.pend) == 3 {
		var ambe [3][9]byte
		for i, p := range r.pend {
			f, err := r.sess.Encode(p)
			if err != nil {
				f = vocoder.Silence()
			}
			ambe[i] = f
		}
		r.pend = r.pend[:0]
		data := r.tx.Next(ambe)
		dt := dmr.DTVoice
		if r.tx.Seq() == 0 {
			dt = dmr.DTVoiceSync
		}
		r.observe(data, dt, r.tx.Seq())
	}
}

func (r *analogRx) start() {
	sess, err := r.a.n.eng.Vocoder().Acquire()
	if err != nil {
		r.a.n.log.Warn("analog: vocoder busy, reception not recorded", "err", err)
		return
	}
	cfg := r.a.cfg
	r.sess, r.on, r.stream = sess, true, rand.Uint32()|1
	r.tx = dmr.NewVoiceTx(dmr.LC{FLCO: dmr.FLCOGroup, Src: cfg.RadioID, Dst: cfg.Talkgroup}, 0, true)
	for _, h := range r.tx.Header() {
		r.observe(h, dmr.DTVoiceLCHeader, 0)
	}
}

func (r *analogRx) end() {
	if !r.on {
		return
	}
	r.observe(r.tx.Terminator(), dmr.DTTerminatorLC, 0)
	r.sess.Release()
	r.on, r.sess, r.pend = false, nil, r.pend[:0]
}

func (r *analogRx) observe(data []byte, dt dmr.DataType, seq uint8) {
	cfg := r.a.cfg
	b := engine.Burst{Channel: analogChannel, Src: cfg.RadioID, Dst: cfg.Talkgroup, DT: dt, VSeq: seq,
		StreamID: r.stream, Origin: "rf", At: time.Now()}
	copy(b.Data[:], data)
	r.a.n.eng.Observe(b)
}

// ---- transmit ----

func (a *analogPort) isKeyed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keyed
}

// send takes the engine's bursts for this channel: voice is decoded and
// played to the radio; data bursts have no analog equivalent.
func (a *analogPort) send(b engine.Burst) error {
	switch b.DT {
	case dmr.DTVoiceLCHeader:
		return a.key()
	case dmr.DTVoiceSync, dmr.DTVoice:
		if err := a.key(); err != nil {
			return err
		}
		a.mu.Lock()
		sess, in := a.txSess, a.playIn
		a.txLast = time.Now()
		a.mu.Unlock()
		if sess == nil || in == nil {
			return errors.New("analog: not keyed")
		}
		gain := dbGain(a.cfg.TXGain)
		pcm := make([]int16, vocoder.FrameSamples)
		out := make([]byte, 0, 3*vocoder.FrameSamples*2)
		for _, f := range dmr.ExtractAMBE(b.Data[:]) {
			if err := sess.Decode(f, pcm); err != nil {
				return err
			}
			for _, s := range pcm {
				v := int16(math.Max(-32768, math.Min(32767, float64(s)*gain)))
				out = binary.LittleEndian.AppendUint16(out, uint16(v))
			}
		}
		_, err := in.Write(out)
		return err
	case dmr.DTTerminatorLC:
		go a.unkey()
	}
	return nil
}

func (a *analogPort) key() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keyed {
		return nil
	}
	sess, err := a.n.eng.Vocoder().Acquire()
	if err != nil {
		return err
	}
	dev := a.cfg.PlaybackDevice
	if dev == "" {
		dev = a.cfg.Device
	}
	cmd := exec.Command("aplay", "-q", "-D", dev, "-f", "S16_LE", "-r", "8000", "-c", "1", "-t", "raw", "--buffer-time=200000")
	in, err := cmd.StdinPipe()
	if err != nil {
		sess.Release()
		return err
	}
	if err := cmd.Start(); err != nil {
		sess.Release()
		return err
	}
	a.setPTT(true)
	a.keyed, a.keyedAt, a.txLast = true, time.Now(), time.Now()
	a.player, a.playIn, a.txSess = cmd, in, sess
	// Silence while the radio's transmitter comes up.
	_, _ = in.Write(make([]byte, 16*max(a.cfg.TXDelayMs, 0)))
	return nil
}

func (a *analogPort) unkey() {
	a.mu.Lock()
	if !a.keyed || a.unkeying {
		a.mu.Unlock()
		return
	}
	a.unkeying = true
	cmd, in, sess := a.player, a.playIn, a.txSess
	a.mu.Unlock()
	// Tail, then let the player drain before releasing PTT.
	_, _ = in.Write(make([]byte, 16*max(a.cfg.TailMs, 0)))
	_ = in.Close()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
	}
	a.setPTT(false)
	sess.Release()
	a.mu.Lock()
	a.keyed, a.unkeying, a.player, a.playIn, a.txSess = false, false, nil, nil, nil
	a.mu.Unlock()
}

// watch releases PTT when a transmission ended without a terminator, and
// at shutdown.
func (a *analogPort) watch(ctx context.Context) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			a.unkey()
			a.setPTT(false)
			return
		case <-t.C:
			a.mu.Lock()
			stale := a.keyed && !a.unkeying && time.Since(a.txLast) > time.Second
			a.mu.Unlock()
			if stale {
				a.unkey()
			}
		}
	}
}

func (a *analogPort) setPTT(on bool) {
	p := a.cfg.PTTPin
	if p < 0 {
		return
	}
	if a.cfg.PTTInvert {
		on = !on
	}
	v := "dl"
	if on {
		v = "dh"
	}
	if err := exec.Command("pinctrl", "set", strconv.Itoa(p), "op", v).Run(); err != nil {
		a.n.log.Warn("analog: PTT GPIO", "pin", p, "err", err)
	}
}

// cosLoop polls the radio's carrier output (pinctrl level, 20 times a second).
func (a *analogPort) cosLoop(ctx context.Context) {
	p := strconv.Itoa(a.cfg.COSPin)
	_ = exec.Command("pinctrl", "set", p, "ip", "pu").Run()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			out, err := exec.Command("pinctrl", "lev", p).Output()
			if err != nil {
				continue
			}
			hi := strings.TrimSpace(string(out)) == "1"
			a.cos.Store(hi != a.cfg.COSInvert)
		}
	}
}
