package engine

import (
	"context"
	"errors"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// EncodePCM converts 8 kHz mono PCM to AMBE frames (20 ms each).
func (e *Engine) EncodePCM(pcm []int16) ([][9]byte, error) {
	if !e.voc.Available() {
		return nil, errors.New("vocoder not available on this node")
	}
	sess, err := e.voc.Acquire()
	if err != nil {
		return nil, err
	}
	defer sess.Release()
	n := (len(pcm) + vocoder.FrameSamples - 1) / vocoder.FrameSamples
	out := make([][9]byte, 0, n)
	buf := make([]int16, vocoder.FrameSamples)
	for i := 0; i < n; i++ {
		clear(buf)
		copy(buf, pcm[i*vocoder.FrameSamples:min(len(pcm), (i+1)*vocoder.FrameSamples)])
		f, err := sess.Encode(buf)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// Announce transmits pre-encoded AMBE frames on a channel as soon as it is
// free (waiting up to wait), like a dispatcher transmission: it is arbitrated
// against PTT and recorded. label names the source in the call log.
func (e *Engine) Announce(ctx context.Context, channelID, label string, dst uint32, group bool, frames [][9]byte, wait time.Duration) error {
	return e.AnnounceNotify(ctx, channelID, label, dst, group, frames, wait, nil)
}

// AnnounceNotify is Announce with a callback once the channel is taken and
// the transmission starts. Cancelling ctx stops waiting or ends the
// transmission with a terminator.
func (e *Engine) AnnounceNotify(ctx context.Context, channelID, label string, dst uint32, group bool, frames [][9]byte, wait time.Duration, onAir func()) error {
	if dst == 0 {
		return errors.New("destination required")
	}
	if len(frames) == 0 {
		return errors.New("nothing to transmit")
	}
	deadline := time.Now().Add(wait)
	var s *pttSession
	var cc uint8
	var clear bool
	for {
		e.mu.Lock()
		c, ok := e.chans[channelID]
		if !ok {
			e.mu.Unlock()
			return errors.New("unknown channel")
		}
		online := c.spec.Online == nil || c.spec.Online()
		if online && !busyFor(c, "") && c.txActive == nil && !e.radioBusyLocked(c) && e.cfg.DispatcherID != 0 {
			s = &pttSession{e: e, user: label, announce: true, chID: channelID, dst: dst, group: group, stream: newStreamID(),
				started: time.Now(), lastSeen: time.Now(), ended: make(chan string, 1), stopCh: make(chan string, 1)}
			c.txActive = s
			c.state, c.owner = "tx", label
			e.emitLocked("channel", e.channelView(c))
			cc, clear = c.spec.CC, c.spec.Clear
			e.mu.Unlock()
			break
		}
		dispatcherMissing := e.cfg.DispatcherID == 0
		e.mu.Unlock()
		if dispatcherMissing {
			return errors.New("dispatcher DMR ID not configured")
		}
		if time.Now().After(deadline) {
			return ErrBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	defer func() {
		e.mu.Lock()
		if c, ok := e.chans[channelID]; ok && c.txActive == s {
			c.txActive = nil
			if c.call != nil && c.call.streamID == s.stream {
				e.endCallLocked(c, time.Now())
			}
			if c.state == "tx" {
				e.toHangLocked(c, "", time.Now())
			}
		}
		e.mu.Unlock()
	}()

	cfg := e.Config()
	if clear {
		cfg.BasicPrivacyTX, cfg.EnhancedPrivacyTxKey = false, 0
	}
	lc := dmr.LC{FLCO: dmr.FLCOGroup, Dst: dst, Src: cfg.DispatcherID}
	if !group {
		lc.FLCO = dmr.FLCOPrivate
	}
	tx := dmr.NewVoiceTx(lc, cc, false)
	applyTxPrivacy(tx, cfg)
	send := func(data []byte, dt dmr.DataType, seq uint8) {
		b := Burst{Channel: channelID, Src: cfg.DispatcherID, Dst: dst, Private: !group, DT: dt, VSeq: seq,
			StreamID: s.stream, Origin: "dispatcher", At: time.Now()}
		copy(b.Data[:], data)
		e.mu.Lock()
		var fn func(Burst) error
		if c, ok := e.chans[channelID]; ok {
			fn = c.spec.Send
		}
		e.mu.Unlock()
		if fn != nil {
			if err := fn(b); err != nil {
				e.log.Warn("announcement send", "err", err)
			}
		}
		e.Observe(b)
	}
	if onAir != nil {
		onAir()
	}
	for _, h := range tx.Header() {
		send(h, dmr.DTVoiceLCHeader, 0)
	}
	if pi := tx.PIHeader(); pi != nil {
		send(pi, dmr.DTPIHeader, 0)
	}
	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	for i := 0; i < len(frames); i += 3 {
		select {
		case <-ctx.Done():
			send(tx.Terminator(), dmr.DTTerminatorLC, 0)
			return ctx.Err()
		case <-tick.C:
		}
		var trio [3][9]byte
		for k := 0; k < 3; k++ {
			if i+k < len(frames) {
				trio[k] = frames[i+k]
			} else {
				trio[k] = vocoder.Silence()
			}
		}
		burst := tx.Next(trio)
		dt := dmr.DTVoice
		if tx.Seq() == 0 {
			dt = dmr.DTVoiceSync
		}
		send(burst, dt, tx.Seq())
	}
	<-tick.C
	send(tx.Terminator(), dmr.DTTerminatorLC, 0)
	return nil
}
