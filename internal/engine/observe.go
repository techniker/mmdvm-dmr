package engine

import (
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// Observe processes a burst seen on a channel.
func (e *Engine) Observe(b Burst) {
	if b.At.IsZero() {
		b.At = time.Now()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.chans[b.Channel]
	if !ok {
		return
	}
	if b.Origin != "dispatcher" {
		c.lastRx = b.At
		if b.RSSI != 0 {
			v := b.RSSI
			c.rssi = &v
		}
	}
	switch b.DT {
	case dmr.DTVoiceLCHeader:
		if lc, ok := dmr.DecodeFullLC(b.Data[:], dmr.DTVoiceLCHeader); ok {
			e.voiceStartLocked(c, b, &lc)
		} else {
			e.voiceStartLocked(c, b, nil)
		}
	case dmr.DTVoiceSync, dmr.DTVoice:
		if !e.voiceFrameLocked(c, b) {
			return // held back: not (yet) a real transmission
		}
	case dmr.DTPIHeader:
		e.piHeaderLocked(c, b)
	case dmr.DTTerminatorLC:
		if c.call != nil && c.call.streamID == b.StreamID {
			e.endCallLocked(c, b.At)
		}
	case dmr.DTCSBK:
		e.csbkLocked(c, b)
	case dmr.DTDataHeader:
		e.dataHeaderLocked(c, b)
	case dmr.DTRate12, dmr.DTRate34, dmr.DTRate1:
		e.dataBlockLocked(c, b)
	}
	if b.Origin != "dispatcher" && c.state != "rx" && c.state != "tx" &&
		(b.DT == dmr.DTVoiceLCHeader || b.DT == dmr.DTVoiceSync || b.DT == dmr.DTVoice ||
			b.DT == dmr.DTDataHeader || b.DT == dmr.DTCSBK) {
		c.state, c.owner = "rx", ""
		e.emitLocked("channel", e.channelView(c))
	}
}

// Quiet reports whether a channel has been idle (no call, no hang time,
// nothing queued) and without received bursts for at least d.
func (e *Engine) Quiet(channelID string, d time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.chans[channelID]
	if !ok {
		return false
	}
	return c.state == "idle" && c.data == nil && len(c.pending) == 0 && c.txActive == nil && time.Since(c.lastRx) >= d
}

// Busy reports whether a channel is in use by somebody other than owner.
func (e *Engine) Busy(channelID, owner string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.chans[channelID]
	if !ok {
		return true
	}
	return busyFor(c, owner) || e.radioBusyLocked(c)
}

// radioBusyLocked reports whether another channel on the same radio is on
// air (receiving or transmitting) right now.
func (e *Engine) radioBusyLocked(c *channel) bool {
	if c.spec.Radio == "" {
		return false
	}
	for _, o := range e.chans {
		if o == c || o.spec.Radio != c.spec.Radio {
			continue
		}
		if o.state == "rx" || o.state == "tx" || o.txActive != nil || o.data != nil || o.call != nil {
			return true
		}
	}
	return false
}

func busyFor(c *channel, owner string) bool {
	switch c.state {
	case "idle":
		return false
	case "hang":
		// Hang time after a radio transmission (no owner) is there so somebody
		// can answer: it does not block dispatchers. A dispatcher's own hang
		// time is reserved for that dispatcher.
		return c.owner != "" && c.owner != owner
	}
	return true
}

// ---- voice ----

func (e *Engine) voiceStartLocked(c *channel, b Burst, lc *dmr.LC) {
	src, dst, private := b.Src, b.Dst, b.Private
	emergency := false
	if lc != nil {
		if lc.Src != 0 {
			src, dst = lc.Src, lc.Dst
			private = lc.FLCO == dmr.FLCOPrivate
		}
		emergency = lc.Emergency()
	}
	if c.call != nil && c.call.streamID != b.StreamID && b.At.Sub(c.call.last) < 700*time.Millisecond {
		return // channel held by another live stream: first come, first served
	}
	if c.call != nil {
		if c.call.streamID == b.StreamID && c.call.rec.Src == src {
			if emergency && !c.call.rec.Emergency {
				c.call.rec.Emergency = true
				if c.call.rec.Restricted {
					e.restrictLocked(c.call)
					e.emitLocked("call_update", *c.call.rec)
					e.emitLocked("channel", e.channelView(c))
				}
				e.raiseEmergencyLocked(src, c.spec.ID, "call")
			}
			return
		}
		e.endCallLocked(c, b.At)
	}
	e.startCallLocked(c, b, src, dst, private, emergency)
	if lc != nil {
		e.privacyLCLocked(c, *lc)
	}
}

func (e *Engine) startCallLocked(c *channel, b Burst, src, dst uint32, private, emergency bool) {
	typ := "group"
	if private {
		typ = "private"
	}
	rec := &model.Call{ID: store.NewID(), Channel: c.spec.ID, Slot: c.spec.Slot, Src: src, Dst: dst, Type: typ,
		Emergency: emergency, Start: b.At, Origin: b.Origin, Tags: []string{}}
	rec.SrcCallsign, rec.SrcName = e.lookupName(src)
	if typ == "group" {
		rec.DstName = e.tgName(dst)
	} else {
		rec.DstName, _ = e.lookupName(dst)
	}
	if b.Origin == "dispatcher" && c.txActive != nil {
		rec.Dispatcher = c.txActive.user
	}
	ac := &activeCall{rec: rec, streamID: b.StreamID, started: b.At, last: b.At}
	if b.Origin == "dispatcher" && c.txActive != nil && c.txActive.stream == b.StreamID {
		ac.tx = c.txActive
	}
	e.restrictLocked(ac)
	ac.rec.AudioPath, ac.writer = e.openRecording(rec)
	if e.audio.listening(c.idx) {
		ac.startDecoder(e, c.idx)
	}
	c.call = ac
	if b.Origin == "dispatcher" {
		c.state = "tx"
	} else {
		c.state = "rx"
	}
	_ = e.st.SaveCall(rec)
	e.touchSubscriber(src, c.spec.ID, b.At)
	e.emitLocked("call_start", *rec)
	e.emitLocked("channel", e.channelView(c))
	if private && dst == e.cfg.DispatcherID && b.Origin != "dispatcher" {
		e.finishCommandsLocked("remote_monitor", src)
	}
	if emergency {
		e.raiseEmergencyLocked(src, c.spec.ID, "call")
	}
}

// voiceFrameLocked handles a voice burst; false when it was held back (late
// entry from RF that is not confirmed yet, see probeLateEntryLocked).
func (e *Engine) voiceFrameLocked(c *channel, b Burst) bool {
	if c.call != nil && b.StreamID != c.call.streamID && b.At.Sub(c.call.last) < 700*time.Millisecond {
		return true // competing stream on a busy channel: ignored until the current call ends
	}
	if c.call == nil || (b.StreamID != 0 && c.call.streamID != b.StreamID) {
		if b.Origin == "rf" {
			held, ok := e.probeLateEntryLocked(c, b)
			if !ok {
				return false
			}
			// Confirmed: start the call and replay what was held back.
			c.probe = nil
			if c.call != nil {
				e.endCallLocked(c, held[0].At)
			}
			e.startCallLocked(c, held[0], held[0].Src, held[0].Dst, held[0].Private, false)
			for _, h := range held {
				e.voiceBurstLocked(c, h)
			}
			return true
		}
		// Late entry: start the call from the routing metadata, refine from embedded LC.
		if c.call != nil {
			e.endCallLocked(c, b.At)
		}
		e.startCallLocked(c, b, b.Src, b.Dst, b.Private, false)
	}
	e.voiceBurstLocked(c, b)
	return true
}

// voiceBurstLocked adds a voice burst to the running call.
func (e *Engine) voiceBurstLocked(c *channel, b Burst) {
	ac := c.call
	ac.last = b.At
	ambe := dmr.ExtractAMBE(b.Data[:])
	errs := 0
	for i := range ambe {
		errs += dmr.AMBEErrors(ambe[i])
	}
	ac.bits += 141
	ac.errs += errs
	ac.frames++
	if b.RSSI != 0 {
		ac.rssiSum += b.RSSI
		ac.rssiN++
	}
	e.privacyDecideLocked(c)
	clear := ac.clearAMBE(ambe, b.VSeq)
	ac.write(b.At, clear) // raw frames when encrypted without a key
	if !ac.muted {
		ac.feed(clear)
	}

	if b.DT == dmr.DTVoice && b.VSeq >= 1 && b.VSeq <= 4 {
		if emb, ok := dmr.DecodeEMB(b.Data[:]); ok {
			if lcb, done := ac.emb.Add(emb.LCSS, dmr.GetEmbedded(b.Data[:])); done {
				e.embeddedLCLocked(c, lcb)
			}
		}
	}
	if b.VSeq == 0 || b.DT == dmr.DTVoiceSync {
		ber := float64(ac.errs) * 100 / float64(max(ac.bits, 1))
		c.ber = &ber
	}
}

func (e *Engine) embeddedLCLocked(c *channel, raw [9]byte) {
	ac := c.call
	lc := dmr.ParseLC(raw)
	switch lc.FLCO {
	case dmr.FLCOGroup, dmr.FLCOPrivate:
		e.privacyLCLocked(c, lc)
		e.privacyDecideLocked(c)
		changed := false
		if lc.Src != 0 && (ac.rec.Src != lc.Src || ac.rec.Dst != lc.Dst) {
			ac.rec.Src, ac.rec.Dst = lc.Src, lc.Dst
			ac.rec.SrcCallsign, ac.rec.SrcName = e.lookupName(lc.Src)
			if lc.FLCO == dmr.FLCOPrivate {
				ac.rec.Type = "private"
			} else {
				ac.rec.Type = "group"
				ac.rec.DstName = e.tgName(lc.Dst)
			}
			changed = true
		}
		if lc.Emergency() && !ac.rec.Emergency {
			ac.rec.Emergency = true
			changed = true
			e.raiseEmergencyLocked(ac.rec.Src, c.spec.ID, "call")
		}
		if changed {
			e.restrictLocked(ac)
			e.emitLocked("call_update", *ac.rec)
			e.emitLocked("channel", e.channelView(c))
		}
	case dmr.FLCOTalkerAliasHeader, dmr.FLCOTalkerAlias1, dmr.FLCOTalkerAlias2, dmr.FLCOTalkerAlias3:
		if alias, done := ac.ta.Add(raw); done && alias != "" && alias != ac.rec.TalkerAlias {
			ac.rec.TalkerAlias = alias
			e.emitLocked("call_update", *ac.rec)
			e.emitLocked("channel", e.channelView(c))
		}
	case dmr.FLCOGPSInfo:
		if lat, lon, ok := dmr.ParseGPSInfoLC(raw); ok {
			now := time.Now().UTC()
			ac.rec.Position = &model.LatLon{Lat: lat, Lon: lon, TS: now}
			e.positionLocked(model.Position{ID: ac.rec.Src, TS: now, Lat: lat, Lon: lon, Source: "embedded"})
		}
	}
}

func (e *Engine) endCallLocked(c *channel, at time.Time) {
	ac := c.call
	if ac == nil {
		return
	}
	c.call = nil
	if ac.rec.Restricted { // it may go on after a dropout
		e.expectMonitorLocked(ac.rec.Src, ac.rec.Dst, at.Add(monitorResume))
	}
	ac.stopDecoder()
	ac.closeWriter()
	end := at.UTC()
	if end.Before(ac.rec.Start) {
		end = ac.rec.Start
	}
	ac.rec.End = &end
	ac.rec.DurationMs = end.Sub(ac.rec.Start).Milliseconds()
	if ac.bits > 0 {
		ber := float64(ac.errs) * 100 / float64(ac.bits)
		ac.rec.BER = &ber
	}
	if ac.rssiN > 0 {
		r := ac.rssiSum / float64(ac.rssiN)
		ac.rec.RSSI = &r
	}
	ac.rec.Frames = ac.frames
	ac.rec.HasAudio = ac.frames > 0 && ac.rec.AudioPath != ""
	if ac.frames == 0 && ac.rec.AudioPath != "" {
		e.removeRecording(ac.rec.AudioPath)
		ac.rec.AudioPath = ""
	}
	_ = e.st.SaveCall(ac.rec)
	c.lastCall = ac.rec
	e.emitLocked("call_end", *ac.rec)
	owner := ""
	if c.state == "tx" && c.txActive != nil {
		owner = c.txActive.user
	}
	e.toHangLocked(c, owner, at)
	e.emitSubscriber(ac.rec.Src)
}

// LastHeard returns recent calls for the public dashboard.
func (e *Engine) LastHeard(n int) []model.Call {
	list, _ := e.st.Calls(store.CallQuery{Limit: n, HideRestricted: true})
	return list
}
