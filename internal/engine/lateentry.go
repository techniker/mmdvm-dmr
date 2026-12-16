package engine

import (
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
)

// Late entry from RF (voice without a voice header) is held back until it
// is shown to be a real transmission. A simplex hat passes voice sync to the
// host without a colour code check and accepts up to 3 wrong bits in the 48
// sync bits, so now and then noise matches: the hat then delivers 13 frames
// (its sync-loss limit) of noise, which would show up as a short garbled
// call from radio 0 to group 0 at the noise floor.
//
// A late entry is confirmed by a second burst that really carries voice
// sync (the hat marks every sixth burst as sync even when it is only
// counting, so the bits are checked here), or by a decodable embedded LC,
// or by a clean superframe. The held bursts are then replayed, so nothing
// of a real call is lost; unconfirmed bursts are dropped.

type lateProbe struct {
	stream uint32
	held   []Burst
	syncs  int
	errs   int
	bits   int
	emb    dmr.EmbeddedDecoder
	lc     bool
	last   time.Time
}

const (
	probeMaxHeld = 18  // three superframes
	probeGoodBER = 6.0 // % over at least one superframe
)

// probeLateEntryLocked holds b and reports the held bursts and true once
// the late entry is confirmed.
func (e *Engine) probeLateEntryLocked(c *channel, b Burst) ([]Burst, bool) {
	p := c.probe
	if p == nil || p.stream != b.StreamID || b.At.Sub(p.last) > 700*time.Millisecond {
		if p != nil {
			e.dropProbeLocked(c)
		}
		p = &lateProbe{stream: b.StreamID}
		c.probe = p
	}
	p.last = b.At
	p.held = append(p.held, b)
	if s := dmr.DetectSync(b.Data[:]); s == dmr.SyncMSVoice || s == dmr.SyncBSVoice || s == dmr.SyncTDMA1Voice || s == dmr.SyncTDMA2Voice {
		p.syncs++
	}
	for _, a := range dmr.ExtractAMBE(b.Data[:]) {
		p.errs += dmr.AMBEErrors(a)
	}
	p.bits += 141
	if b.DT == dmr.DTVoice && b.VSeq >= 1 && b.VSeq <= 4 {
		if emb, ok := dmr.DecodeEMB(b.Data[:]); ok {
			if raw, done := p.emb.Add(emb.LCSS, dmr.GetEmbedded(b.Data[:])); done {
				lc := dmr.ParseLC(raw)
				p.lc = lc.FLCO == dmr.FLCOGroup || lc.FLCO == dmr.FLCOPrivate
			}
		}
	}
	ber := float64(p.errs) * 100 / float64(p.bits)
	if p.syncs >= 2 || p.lc || len(p.held) >= 6 && ber < probeGoodBER {
		return p.held, true
	}
	if len(p.held) >= probeMaxHeld {
		e.dropProbeLocked(c)
	}
	return nil, false
}

// dropProbeLocked discards an unconfirmed late entry.
func (e *Engine) dropProbeLocked(c *channel) {
	p := c.probe
	c.probe = nil
	if p == nil || len(p.held) == 0 {
		return
	}
	e.noiseBursts++
	e.log.Debug("unconfirmed voice dropped (noise sync)", "channel", c.spec.ID, "frames", len(p.held),
		"ber", float64(p.errs)*100/float64(max(p.bits, 1)), "syncs", p.syncs)
}
