package engine

import (
	"errors"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// pttSession is a dispatcher transmission on one channel.
type pttSession struct {
	e        *Engine
	user     string
	announce bool // announcement playout rather than a console PTT
	chID     string
	dst      uint32
	group    bool
	stream   uint32
	started  time.Time
	mu       sync.Mutex
	buf      [][]int16
	lastSeen time.Time
	ended    chan string
	stopOnce sync.Once
	stopCh   chan string
}

// PTT is the handle returned to the API layer.
type PTT struct{ s *pttSession }

// ErrBusy means the channel is in use.
var ErrBusy = errors.New("channel busy")

// RequestPTT grants a transmission if the channel is free (or in the caller's own hang time).
func (e *Engine) RequestPTT(channelID, user string, dst uint32, group bool) (*PTT, error) {
	if dst == 0 {
		return nil, errors.New("destination required")
	}
	e.mu.Lock()
	c, ok := e.chans[channelID]
	if !ok {
		e.mu.Unlock()
		return nil, errors.New("unknown channel")
	}
	if c.spec.Online != nil && !c.spec.Online() {
		e.mu.Unlock()
		return nil, errors.New("channel offline")
	}
	if busyFor(c, user) || c.txActive != nil || e.radioBusyLocked(c) {
		e.mu.Unlock()
		return nil, ErrBusy
	}
	if e.cfg.DispatcherID == 0 {
		e.mu.Unlock()
		return nil, errors.New("dispatcher DMR ID not configured")
	}
	s := &pttSession{e: e, user: user, chID: channelID, dst: dst, group: group, stream: newStreamID(),
		started: time.Now(), lastSeen: time.Now(), ended: make(chan string, 1), stopCh: make(chan string, 1)}
	c.txActive = s
	c.state, c.owner = "tx", user
	e.emitLocked("channel", e.channelView(c))
	cfg := e.cfg
	cc := c.spec.CC
	if c.spec.Clear {
		cfg.BasicPrivacyTX, cfg.EnhancedPrivacyTxKey = false, 0
	}
	e.mu.Unlock()
	e.st.Audit(user, "ptt", channelID, fmtID(dst))
	go s.run(cfg, cc)
	return &PTT{s: s}, nil
}

// Audio feeds 160 PCM samples (20 ms, 8 kHz) from the dispatcher's microphone.
func (p *PTT) Audio(pcm []int16) {
	if len(pcm) < vocoder.FrameSamples {
		return
	}
	f := make([]int16, vocoder.FrameSamples)
	copy(f, pcm)
	p.s.mu.Lock()
	if len(p.s.buf) < 50 {
		p.s.buf = append(p.s.buf, f)
	}
	p.s.lastSeen = time.Now()
	p.s.mu.Unlock()
}

// Ping extends the lease.
func (p *PTT) Ping() {
	p.s.mu.Lock()
	p.s.lastSeen = time.Now()
	p.s.mu.Unlock()
}

// Release ends the transmission.
func (p *PTT) Release() { p.s.stop("released") }

// Ended reports why the transmission ended.
func (p *PTT) Ended() <-chan string { return p.s.ended }

// Channel is the channel ID.
func (p *PTT) Channel() string { return p.s.chID }

func (s *pttSession) stop(reason string) {
	s.stopOnce.Do(func() { s.stopCh <- reason })
}

func (s *pttSession) run(cfg Config, cc uint8) {
	e := s.e
	reason := "released"
	defer func() {
		e.mu.Lock()
		if c, ok := e.chans[s.chID]; ok && c.txActive == s {
			c.txActive = nil
			if c.call != nil && c.call.streamID == s.stream {
				e.endCallLocked(c, time.Now())
			}
			if c.state == "tx" {
				e.toHangLocked(c, s.user, time.Now())
			}
		}
		e.mu.Unlock()
		s.ended <- reason
	}()

	sess, err := e.voc.Acquire()
	if err != nil {
		reason = "vocoder busy"
		return
	}
	defer sess.Release()

	lc := dmr.LC{FLCO: dmr.FLCOGroup, Dst: s.dst, Src: cfg.DispatcherID}
	if !s.group {
		lc.FLCO = dmr.FLCOPrivate
	}
	tx := dmr.NewVoiceTx(lc, cc, false)
	applyTxPrivacy(tx, cfg)
	send := func(data []byte, dt dmr.DataType, seq uint8) {
		b := Burst{Channel: s.chID, Src: cfg.DispatcherID, Dst: s.dst, Private: !s.group, DT: dt, VSeq: seq,
			StreamID: s.stream, Origin: "dispatcher", At: time.Now()}
		copy(b.Data[:], data)
		e.mu.Lock()
		c, ok := e.chans[s.chID]
		var sendFn func(Burst) error
		if ok {
			sendFn = c.spec.Send
		}
		e.mu.Unlock()
		if sendFn != nil {
			if err := sendFn(b); err != nil {
				e.log.Warn("ptt send", "err", err)
			}
		}
		e.Observe(b)
	}
	for _, h := range tx.Header() {
		send(h, dmr.DTVoiceLCHeader, 0)
	}
	if pi := tx.PIHeader(); pi != nil {
		send(pi, dmr.DTPIHeader, 0)
	}

	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	hard := time.NewTimer(cfg.PTTTimeout)
	defer hard.Stop()
	pcm := make([]int16, vocoder.FrameSamples)
	primed := false
	for {
		select {
		case r := <-s.stopCh:
			reason = r
			send(tx.Terminator(), dmr.DTTerminatorLC, 0)
			return
		case <-hard.C:
			reason = "timeout"
			send(tx.Terminator(), dmr.DTTerminatorLC, 0)
			return
		case <-tick.C:
			s.mu.Lock()
			idle := time.Since(s.lastSeen)
			if !primed && len(s.buf) >= 3 {
				primed = true
			}
			var frames [3][]int16
			for i := 0; i < 3; i++ {
				if primed && len(s.buf) > 0 {
					frames[i] = s.buf[0]
					s.buf = s.buf[1:]
				}
			}
			s.mu.Unlock()
			if idle > 1500*time.Millisecond {
				reason = "timeout"
				send(tx.Terminator(), dmr.DTTerminatorLC, 0)
				return
			}
			var ambe [3][9]byte
			for i := range frames {
				if frames[i] == nil {
					ambe[i] = vocoder.Silence()
					continue
				}
				copy(pcm, frames[i])
				a, err := sess.Encode(pcm)
				if err != nil {
					reason = "vocoder error"
					send(tx.Terminator(), dmr.DTTerminatorLC, 0)
					return
				}
				ambe[i] = a
			}
			burst := tx.Next(ambe)
			seq := tx.Seq()
			dt := dmr.DTVoice
			if seq == 0 {
				dt = dmr.DTVoiceSync
			}
			send(burst, dt, seq)
		}
	}
}
