package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"math"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// UDP ports of the Motorola data services and Hytera equivalents.
const (
	portLRRP       = 4001
	portARS        = 4005
	portTMS        = 4007
	portJobTicket  = 4013 // Motorola job ticket server (CPS default)
	portHyteraLoc  = 3003
	portHyteraText = 5016

	// CSBK opcodes (Motorola FID 0x10 for radio check / emergency alarm).
	csbkRadioCheck    = 0x24
	csbkCallEmergency = 0x27
	csbkPreamble      = 0x3D
	csbkAck           = 0x20
	csbkCallAlert     = 0x1F
	fidMotorola       = 0x10
	cai               = 12
	caiServer         = 13
	caiGroup          = 225
)

type dataRx struct {
	hdr     dmr.DataHeader
	info    dmrdata.HeaderInfo
	blocks  []dmrdata.Block // in order of arrival
	bad     []bool          // block could not be FEC-decoded (placeholder payload)
	intact  map[uint8]dmrdata.Block
	raw     []rawBlock // the received bursts, in order of arrival
	started time.Time
	last    time.Time // last block received
	src     uint32
}

func (d *dataRx) confirmed() bool { return d.info.DPF == dmrdata.DPFConfirmed }

// dataMemory keeps the intact blocks (CRC-9 good, by serial number) of a
// confirmed packet that did not arrive whole. Radios repeat such a packet;
// blocks lost in one attempt are usually intact in another, so attempts
// are combined.
type dataMemory struct {
	blocks map[uint8]dmrdata.Block
	raw    map[int][]rawBlock // receptions per block position, for bit-level combining
	at     time.Time
}

func dataMemKey(i dmrdata.HeaderInfo) string {
	return fmt.Sprintf("%d>%d/%d/%d/%d", i.Src, i.Dst, i.SendSeq, i.BlocksToFollow, i.PadOctets)
}

func headerInfo(h dmr.DataHeader) dmrdata.HeaderInfo {
	return dmrdata.HeaderInfo{DPF: h.DPF, SAP: h.SAP, Group: h.Group, ResponseRequested: h.ResponseRequested,
		Src: h.Src, Dst: h.Dst, BlocksToFollow: h.BlocksToFollow, PadOctets: h.PadOctets, FullMessage: h.FullMessage,
		ReSync: h.ReSync, SendSeq: h.SendSeq, FSN: h.FSN, Class: h.Class, Type: h.Type, Status: h.Status}
}

func dataHeader(i dmrdata.HeaderInfo) dmr.DataHeader {
	return dmr.DataHeader{DPF: i.DPF, SAP: i.SAP, Group: i.Group, ResponseRequested: i.ResponseRequested,
		Src: i.Src, Dst: i.Dst, BlocksToFollow: i.BlocksToFollow, PadOctets: i.PadOctets, FullMessage: i.FullMessage,
		ReSync: i.ReSync, SendSeq: i.SendSeq, FSN: i.FSN, Class: i.Class, Type: i.Type, Status: i.Status}
}

func (e *Engine) dataHeaderLocked(c *channel, b Burst) {
	h, ok := dmr.DecodeDataHeader(b.Data[:])
	if !ok {
		return
	}
	if h.DPF == dmr.DPFProprietary {
		// A proprietary header continues the packet announced by the
		// header before it: it takes the place of its first block and
		// carries the first octets of the user data.
		if d := c.data; d != nil && len(d.blocks) == 0 && d.info.Prefix == nil && d.info.BlocksToFollow > 1 {
			d.info.Prefix = append([]byte(nil), h.Raw[2:10]...)
			d.info.BlocksToFollow--
			d.last = b.At
			e.log.Info("data proprietary header", "src", d.info.Src, "sap", h.SAP, "mfid", fmt.Sprintf("%02x", h.Raw[1]), "octets", fmt.Sprintf("%x", h.Raw[2:10]))
		}
		return
	}
	e.touchSubscriber(h.Src, c.spec.ID, b.At)
	info := headerInfo(h)
	if h.DPF == 1 { // response packet (delivery confirmation at layer 2)
		e.log.Debug("data response", "src", h.Src, "dst", h.Dst, "class", h.Class, "type", h.Type)
		return
	}
	if h.BlocksToFollow == 0 {
		return
	}
	if c.data != nil {
		e.dataAbandonLocked(c.data, "next header")
	}
	c.data = &dataRx{hdr: h, info: info, started: b.At, src: h.Src, intact: map[uint8]dmrdata.Block{}}
}

// dataAbandonLocked keeps the intact blocks of an incomplete reception for
// the radio's next attempt.
func (e *Engine) dataAbandonLocked(d *dataRx, why string) {
	kept := e.rememberLocked(d, time.Now())
	e.log.Info("data packet incomplete", "src", d.info.Src, "dst", d.info.Dst, "blocks", len(d.blocks),
		"expected", d.info.BlocksToFollow, "intactKept", kept, "why", why)
}

func (e *Engine) rememberLocked(d *dataRx, now time.Time) int {
	// Positions are only trustworthy when no burst went missing.
	positional := len(d.raw) == int(d.info.BlocksToFollow)
	if !d.confirmed() || len(d.intact) == 0 && !positional {
		return 0
	}
	key := dataMemKey(d.info)
	mem := e.dataMem[key]
	if mem == nil {
		mem = &dataMemory{blocks: map[uint8]dmrdata.Block{}, raw: map[int][]rawBlock{}}
		e.dataMem[key] = mem
	}
	mem.at = now
	for s, b := range d.intact {
		mem.blocks[s] = b
	}
	if positional {
		for i, r := range d.raw {
			if _, ok := mem.blocks[uint8(i)]; ok {
				continue
			}
			l := append(mem.raw[i], r)
			if len(l) > combineMaxRaw {
				l = l[len(l)-combineMaxRaw:]
			}
			mem.raw[i] = l
		}
	}
	return len(mem.blocks)
}

func blockRate(dt dmr.DataType) uint8 {
	switch dt {
	case dmr.DTRate34:
		return dmrdata.Rate34
	case dmr.DTRate1:
		return dmrdata.Rate1
	}
	return dmrdata.Rate12
}

func (e *Engine) dataBlockLocked(c *channel, b Burst) {
	d := c.data
	if d == nil {
		return
	}
	var payload []byte
	ok := false
	switch b.DT {
	case dmr.DTRate12:
		var p [12]byte
		p, ok = dmr.DecodeRate12(b.Data[:])
		payload = p[:]
	case dmr.DTRate34:
		var p [18]byte
		p, ok = dmr.DecodeRate34(b.Data[:])
		payload = p[:]
	case dmr.DTRate1:
		var p [24]byte
		p, ok = dmr.DecodeRate1(b.Data[:])
		payload = p[:]
	}
	// An undecodable block still takes its place, so the packet completes
	// and the intact blocks can be used.
	blk := dmrdata.Block{Rate: blockRate(b.DT), Confirmed: d.confirmed(), Payload: payload}
	d.blocks = append(d.blocks, blk)
	d.bad = append(d.bad, !ok)
	d.raw = append(d.raw, rawBlock{dt: b.DT, data: b.Data})
	d.last = b.At
	if d.confirmed() && ok {
		if sn, good := dmrdata.ConfirmedBlockOK(blk); good && int(sn) < int(d.info.BlocksToFollow) {
			d.intact[sn] = blk
		}
	}
	if len(d.blocks) < int(d.info.BlocksToFollow) {
		return
	}
	e.finishDataLocked(c, d, b.At)
}

// finishDataLocked ends a reception: after its last block, or once the
// radio has stopped sending when a burst went missing but the blocks kept
// from earlier attempts fill the gap (see tick).
func (e *Engine) finishDataLocked(c *channel, d *dataRx, at time.Time) {
	c.data = nil
	// The radio's data transmission is complete: release the channel at once
	// so replies (ARS/TMS acks, data responses) are not delayed by voice hang time.
	if c.call == nil && c.state == "rx" {
		e.toHangLocked(c, "", at)
	}
	t0 := time.Now()
	pkt, merged, combined, err := e.reassembleLocked(d, at)
	work := time.Since(t0)
	if err != nil {
		e.log.Info("data packet unreadable", "src", d.info.Src, "dst", d.info.Dst, "blocks", len(d.blocks), "err", err)
		return
	}
	toUs := !d.info.Group && d.info.Dst == e.cfg.DispatcherID
	complete := pkt.CRCOK && len(pkt.FailedBlocks) == 0
	// Confirmed data addressed to us must be answered within ~180 ms
	// (ETSI TS 102 361-3 A.1), so the response bypasses the queue.
	answered := false
	if d.info.ResponseRequested && toUs && complete {
		e.sendDataResponseLocked(c, d.info)
		answered = true
	}
	lost := 0
	for _, x := range d.bad {
		if x {
			lost++
		}
	}
	lvl := slog.LevelDebug
	if !complete || merged > 0 || combined > 0 || lost > 0 || toUs {
		lvl = slog.LevelInfo
	}
	e.log.Log(context.Background(), lvl, "data packet", "src", d.info.Src, "dst", d.info.Dst, "group", d.info.Group,
		"sap", d.info.SAP, "seq", d.info.SendSeq, "blocks", len(d.blocks), "undecodable", lost,
		"crc9Failed", len(pkt.FailedBlocks), "recoveredFromRetry", merged, "combined", combined, "crcOK", pkt.CRCOK,
		"confirmed", d.info.DPF == dmrdata.DPFConfirmed, "answered", answered,
		"ms", at.Sub(d.started).Milliseconds(), "decodeMs", work.Milliseconds())
	if !complete {
		return
	}
	// A late response makes the radio retransmit: answer again, process once.
	key := fmt.Sprintf("%d/%d/%x", pkt.Src, d.info.SendSeq, crc32.ChecksumIEEE(pkt.Data))
	if t, dup := e.dataSeen[key]; dup && at.Sub(t) < 30*time.Second {
		e.log.Info("data packet repeated, handled before", "src", pkt.Src, "seq", d.info.SendSeq)
		return
	}
	e.dataSeen[key] = at
	if len(e.dataSeen) > 512 {
		for k, t := range e.dataSeen {
			if at.Sub(t) > 30*time.Second {
				delete(e.dataSeen, k)
			}
		}
	}
	e.handlePacketLocked(c, pkt)
}

// dataCompleteLocked reports whether every block of a confirmed packet is
// at hand intact, from this attempt or kept from earlier ones.
func (e *Engine) dataCompleteLocked(d *dataRx) bool {
	if !d.confirmed() {
		return false
	}
	mem := e.dataMem[dataMemKey(d.info)]
	for i := 0; i < int(d.info.BlocksToFollow); i++ {
		if _, ok := d.intact[uint8(i)]; ok {
			continue
		}
		if mem == nil {
			return false
		}
		if _, ok := mem.blocks[uint8(i)]; !ok {
			return false
		}
	}
	return true
}

// reassembleLocked builds the packet of a completed reception. A confirmed
// packet is put together by serial number from this attempt's intact
// blocks, then blocks kept from earlier attempts, then whatever arrived in
// that position. Blocks still damaged are then repaired, where possible,
// by combining their receptions bit by bit (datacombine.go). merged counts
// blocks taken from earlier attempts, combined blocks repaired that way.
func (e *Engine) reassembleLocked(d *dataRx, now time.Time) (pkt dmrdata.Packet, merged, combined int, err error) {
	for k, m := range e.dataMem {
		if now.Sub(m.at) > time.Minute {
			delete(e.dataMem, k)
		}
	}
	if !d.confirmed() {
		p, err := dmrdata.Reassemble(d.info, d.blocks)
		return p, 0, 0, err
	}
	key := dataMemKey(d.info)
	mem := e.dataMem[key]
	n := int(d.info.BlocksToFollow)
	blocks := make([]dmrdata.Block, n)
	for i := 0; i < n; i++ {
		var kept dmrdata.Block
		have := false
		if mem != nil {
			kept, have = mem.blocks[uint8(i)]
		}
		if b, ok := d.intact[uint8(i)]; ok {
			blocks[i] = b
		} else if have {
			blocks[i] = kept
			merged++
		} else if i < len(d.blocks) {
			blocks[i] = d.blocks[i]
		} else {
			rate := d.blocks[len(d.blocks)-1].Rate
			blocks[i] = dmrdata.Block{Rate: rate, Confirmed: true, Payload: make([]byte, dmrdata.BlockSize(rate))}
		}
	}
	p, err := dmrdata.Reassemble(d.info, blocks)
	if err == nil && !(p.CRCOK && len(p.FailedBlocks) == 0) && mem != nil {
		failed := p.FailedBlocks
		recs := map[int][]rawBlock{}
		for _, i := range failed {
			if len(d.raw) == n {
				recs[i] = append(recs[i], d.raw[i])
			}
			recs[i] = append(recs[i], mem.raw[i]...)
		}
		if len(failed) > 0 {
			if p2, k, ok := combineBlocks(d.info, blocks, failed, recs); ok {
				p, combined = p2, k
			} else {
				// How far apart the receptions of each damaged block are: 0
				// means the same bits were wrong every time (a tuning or level
				// problem, not noise), which combining cannot repair.
				var diffs []string
				for _, i := range failed {
					diffs = append(diffs, fmt.Sprintf("block %d: %d receptions, differing bits %v", i, len(recs[i]), receptionDiffs(recs[i])))
				}
				if len(recs[failed[0]]) > 1 {
					e.log.Info("data packet not repairable from repeats", "src", d.info.Src, "seq", d.info.SendSeq, "blocks", strings.Join(diffs, "; "))
				}
			}
		}
	}
	if err == nil && p.CRCOK && len(p.FailedBlocks) == 0 {
		delete(e.dataMem, key)
	} else {
		e.rememberLocked(d, now)
	}
	return p, merged, combined, err
}

func (e *Engine) handlePacketLocked(c *channel, pkt dmrdata.Packet) {
	u, err := dmrdata.DecodeUDP(pkt)
	if err != nil {
		if text, ok := dmrdata.DecodeShortDataText(pkt.SAP, pkt.Data); ok && text != "" {
			e.inboundTextLocked(c, pkt.Src, pkt.Dst, pkt.Group, text)
			return
		}
		e.log.Info("data packet not understood", "src", pkt.Src, "sap", pkt.SAP, "err", err, "data", fmt.Sprintf("%x", pkt.Data))
		return
	}
	port := u.DstPort
	if port == 0 {
		port = guessPort(u.Payload)
		if pkt.SAP == dmrdata.SAPUDPIPComp {
			// Manufacturer port identifiers without a known mapping: log
			// them so new services (e.g. job tickets) can be identified.
			if h, err := dmrdata.ParseCompressedHeader(pkt.Data); err == nil {
				e.log.Info("data to unmapped port identifier", "src", pkt.Src, "dst", pkt.Dst, "spid", h.SPID, "dpid", h.DPID,
					"said", h.SAID, "daid", h.DAID, "guessed", port, "packet", fmt.Sprintf("%x", pkt.Data))
			}
		}
		if port != 0 {
			// Replies go back to the service the payload belongs to.
			if u.SrcPort == 0 {
				u.SrcPort = port
			}
			u.DstPort = port
		}
	}
	if port == portJobTicket || isJobTicketText(u.Payload) {
		e.log.Info("job ticket data", "src", pkt.Src, "dst", pkt.Dst, "group", pkt.Group, "sap", pkt.SAP,
			"srcPort", u.SrcPort, "dstPort", u.DstPort, "prefix", fmt.Sprintf("%x", pkt.Prefix), "packet", fmt.Sprintf("%x", pkt.Data))
	}
	switch port {
	case portARS:
		a, err := dmrdata.ParseARS(u.Payload)
		if err != nil {
			return
		}
		e.arsLocked(c, pkt, u, a)
	case portTMS:
		t, err := dmrdata.ParseTMS(u.Payload)
		if err != nil {
			e.log.Info("text message not understood", "src", pkt.Src, "err", err, "payload", fmt.Sprintf("%x", u.Payload))
			return
		}
		e.log.Info("text message service", "src", pkt.Src, "kind", t.Kind, "seq", t.Seq, "ackRequested", t.AckRequested, "chars", len([]rune(t.Text)))
		switch t.Kind {
		case "text":
			e.inboundTextLocked(c, pkt.Src, pkt.Dst, pkt.Group, t.Text)
			if t.AckRequested && !pkt.Group {
				e.replyUDPLocked(c, pkt, u, dmrdata.BuildTMSAck(t.Seq))
			}
		case "ack":
			e.tmsAckLocked(pkt.Src, t.Seq)
		}
	case portLRRP:
		r, err := dmrdata.ParseLRRP(u.Payload)
		if err != nil && !r.HasPos {
			return
		}
		e.lrrpLocked(pkt.Src, r)
	case dmrdata.PortBMS:
		if b, err := dmrdata.ParseBMS(u.Payload); err == nil {
			e.bmsLocked(c, pkt, u, b)
		}
	case portHyteraLoc:
		loc, err := dmrdata.ParseHyteraLocation(u.Payload)
		if err != nil {
			// Report types we do not read may carry more than a position.
			e.log.Info("Hytera location service not understood", "src", pkt.Src, "err", err, "payload", fmt.Sprintf("%x", u.Payload))
			return
		}
		if loc.Valid {
			spd, hdg := loc.SpeedKmh, loc.Heading
			p := model.Position{ID: pkt.Src, TS: time.Now().UTC(), Lat: loc.Lat, Lon: loc.Lon,
				SpeedKmh: &spd, Heading: &hdg, Source: "hytera"}
			if loc.Time != nil {
				p.TS = loc.Time.UTC()
			}
			e.positionLocked(p)
		}
	case portHyteraText:
		t, err := dmrdata.ParseHyteraText(u.Payload)
		if err != nil {
			e.log.Info("Hytera text service not understood", "src", pkt.Src, "err", err, "payload", fmt.Sprintf("%x", u.Payload))
			return
		}
		if t.Text != "" {
			e.inboundTextLocked(c, pkt.Src, pkt.Dst, pkt.Group, t.Text)
		}
	default:
		e.log.Info("unhandled UDP data", "src", pkt.Src, "port", u.DstPort, "payload", fmt.Sprintf("%x", u.Payload))
	}
}

// arsRefresh is the re-registration interval requested from radios (30 min units).
const arsRefresh = 1

func (e *Engine) arsLocked(c *channel, pkt dmrdata.Packet, u dmrdata.UDP, a dmrdata.ARS) {
	src := pkt.Src
	switch a.Kind {
	case "register", "user_register":
		e.st.SetOnline(src, true)
		e.arsSeen[src] = time.Now()
		if !e.cfg.ARSEnabled {
			break
		}
		e.replyUDPLocked(c, pkt, u, dmrdata.BuildARSAck(arsRefresh))
		// Follow-up requests go out after the ack (radios ignore commands
		// that arrive while they wait for it).
		radio, ch := src, c.spec.ID
		time.AfterFunc(1500*time.Millisecond, func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			c, ok := e.chans[ch]
			if !ok {
				return
			}
			if e.cfg.BatteryPoll > 0 {
				e.sendUDPLocked(c, radio, false, dmrdata.PortBMS, dmrdata.BuildBMSDiscovery())
			}
			if e.cfg.LocatePeriod > 0 {
				id := []byte(fmt.Sprintf("t%d", radio))
				e.sendUDPLocked(c, radio, false, portLRRP, dmrdata.BuildLRRPTriggeredPeriodic(id, int(e.cfg.LocatePeriod/time.Second)))
			}
		})
	case "ack": // answer to our ARS query: radio is present
		e.st.SetOnline(src, true)
		e.arsSeen[src] = time.Now()
	case "deregister", "user_deregister":
		e.st.SetOnline(src, false)
		delete(e.arsSeen, src)
	}
	e.emitSubscriber(src)
}

// tickPresenceLocked marks radios offline that missed their ARS refresh.
func (e *Engine) tickPresenceLocked(now time.Time) {
	limit := time.Duration(arsRefresh)*30*time.Minute + 2*time.Minute
	for id, t := range e.arsSeen {
		if now.Sub(t) > limit {
			delete(e.arsSeen, id)
			e.st.SetOnline(id, false)
			e.emitSubscriber(id)
		}
	}
}

func (e *Engine) lrrpLocked(src uint32, r dmrdata.LRRPReport) {
	if r.HasPos {
		ts := time.Now().UTC()
		if r.Time != nil {
			ts = r.Time.UTC()
		}
		p := model.Position{ID: src, TS: ts, Lat: r.Lat, Lon: r.Lon, Alt: r.Alt, SpeedKmh: r.SpeedKmh,
			Heading: r.Heading, AccuracyM: r.RadiusM, Source: "lrrp"}
		e.positionLocked(p)
	}
	if r.Battery != nil {
		e.st.SetBattery(src, model.Battery{Percent: r.Battery, TS: time.Now().UTC()})
		e.emitSubscriber(src)
	}
	e.lrrpResultLocked(src, r)
}

func (e *Engine) positionLocked(p model.Position) {
	if !(math.Abs(p.Lat) <= 90 && math.Abs(p.Lon) <= 180) { // also NaN
		return
	}
	e.st.AddPosition(p)
	e.emitLocked("position", p)
	if em, ok := e.emerg[p.ID]; ok && em.State != "cleared" {
		pp := p
		em.Position = &pp
		e.st.SaveEmergency(*em)
		e.emitLocked("emergency", *em)
	}
	e.emitSubscriber(p.ID)
}

// ---- CSBK ----

func (e *Engine) csbkLocked(c *channel, b Burst) {
	cs, ok := dmr.DecodeCSBK(b.Data[:])
	if !ok {
		return
	}
	e.monitorRequestLocked(cs, b.Origin)
	switch cs.Opcode {
	case csbkCallEmergency:
		src := cs.Src()
		e.touchSubscriber(src, c.spec.ID, b.At)
		e.raiseEmergencyLocked(src, c.spec.ID, "alarm")
		// The radio repeats its alarm until it is acknowledged on air. The ack
		// is only sent once an operator has acknowledged the emergency; a
		// repeated alarm after that gets the ack again.
		if em, ok := e.emerg[src]; ok && em.State == "acked" && e.cfg.EmergencyAutoAck &&
			e.cfg.DispatcherID != 0 && cs.FID == fidMotorola {
			e.ackEmergencyAlarmLocked(c, src)
		}
	case csbkCallAlert:
		// Bytes 4-6 = alerted radio, 7-9 = caller.
		if cs.FID == fidMotorola && e.cfg.DispatcherID != 0 && cs.Dst() == e.cfg.DispatcherID {
			caller := cs.Src()
			e.touchSubscriber(caller, c.spec.ID, b.At)
			e.ackCallAlertLocked(c, caller)
			e.inboundAlertLocked(c, caller)
		}
	case csbkAck:
		// Call alert acknowledgement: bytes 4-6 = caller (us), 7-9 = alerted radio.
		if cs.FID == fidMotorola && cs.Dst() == e.cfg.DispatcherID {
			radio := cs.Src()
			e.touchSubscriber(radio, c.spec.ID, b.At)
			if svc := cs.Data[0] & 0x3F; svc != csbkCallAlert && svc != csbkCallEmergency {
				e.logCSBK(cs, b.Origin)
			}
			e.callAlertAckLocked(radio)
		}
	case csbkRadioCheck:
		// Bytes 4-6 = checker, 7-9 = checked radio; byte 3 = 0x00 request, 0x80 answer.
		if cs.FID == fidMotorola && (cs.Data[1] == extInhibitAck || cs.Data[1] == extUninhibitAck) {
			radio := cs.Src()
			e.touchSubscriber(radio, c.spec.ID, b.At)
			e.inhibitAnswerLocked(radio, cs.Data[1] == extInhibitAck)
		} else if cs.Data[1] == extCheckAck {
			responder := cs.Src()
			e.touchSubscriber(responder, c.spec.ID, b.At)
			e.radioCheckAnswerLocked(responder)
		} else if cs.Data[1] == extCheck && cs.FID == fidMotorola && b.Origin != "dispatcher" &&
			e.cfg.DispatcherID != 0 && cs.Src() == e.cfg.DispatcherID {
			checker := cs.Dst()
			e.touchSubscriber(checker, c.spec.ID, b.At)
			e.answerRadioCheckLocked(c, cs, checker)
		} else if cs.Data[1] != extCheck {
			e.logCSBK(cs, b.Origin)
		}
	case csbkPreamble:
	default:
		e.logCSBK(cs, b.Origin)
	}
}

// ---- outbound data ----

// dataTarget picks the channel to reach a radio: where it was last heard, else the first online channel.
func (e *Engine) dataTargetLocked(radio uint32, group bool) []*channel {
	if !group {
		if sub, ok := e.st.Subscriber(radio); ok && sub.LastChannel != "" {
			if c, ok := e.chans[sub.LastChannel]; ok {
				return []*channel{c}
			}
		}
	}
	var out []*channel
	for _, id := range e.order {
		c := e.chans[id]
		if c.spec.Online == nil || c.spec.Online() {
			out = append(out, c)
			if !group {
				break
			}
		}
	}
	return out
}

func serverIP(id uint32) [4]byte { return dmrdata.RadioIP(id, caiServer) }

// sendUDPLocked sends a UDP datagram to a radio (or group) as unconfirmed rate 1/2 data.
func (e *Engine) sendUDPLocked(c *channel, dst uint32, group bool, port uint16, payload []byte) {
	dstIP := dmrdata.RadioIP(dst, cai)
	if group {
		dstIP = dmrdata.RadioIP(dst, caiGroup)
	}
	e.sendUDPFromLocked(c, e.cfg.DispatcherID, dmrdata.UDP{SrcIP: serverIP(e.cfg.DispatcherID), DstIP: dstIP,
		SrcPort: port, DstPort: port, Payload: payload}, dst, group)
}

// replyUDPLocked answers a datagram from the identity the radio addressed
// (DMR and IP destination, ports swapped), as MOTOTRBO servers do.
func (e *Engine) replyUDPLocked(c *channel, pkt dmrdata.Packet, u dmrdata.UDP, payload []byte) {
	src := pkt.Dst
	if pkt.Group || src == 0 {
		src = e.cfg.DispatcherID
	}
	srcIP := u.DstIP
	if pkt.Group {
		srcIP = serverIP(src)
	}
	e.sendUDPFromLocked(c, src, dmrdata.UDP{SrcIP: srcIP, DstIP: u.SrcIP, SrcPort: u.DstPort, DstPort: u.SrcPort,
		Payload: payload}, pkt.Src, false)
}

func (e *Engine) sendUDPFromLocked(c *channel, src uint32, u dmrdata.UDP, dst uint32, group bool) {
	ip := dmrdata.BuildIPv4UDP(u)
	bursts, err := e.buildDataLocked(c, src, dst, group, ip)
	if err != nil {
		e.log.Warn("build data", "err", err)
		return
	}
	e.queueLocked(c, bursts)
}

func (e *Engine) buildDataLocked(c *channel, src, dst uint32, group bool, data []byte) ([]Burst, error) {
	pad, blocks := dmrdata.Segment(data, dmrdata.Rate12, false)
	if len(blocks) == 0 || len(blocks) > 127 {
		return nil, errors.New("data too large")
	}
	stream := newStreamID()
	mk := func(dt dmr.DataType) Burst {
		return Burst{Channel: c.spec.ID, Src: src, Dst: dst, Private: !group, DT: dt, StreamID: stream, Origin: "dispatcher"}
	}
	var out []Burst
	// Preamble CSBKs wake up radios in battery-save mode.
	for i := e.cfg.DataPreambles; i > 0; i-- {
		b := mk(dmr.DTCSBK)
		var cs dmr.CSBK
		cs.LB = true
		cs.Opcode = csbkPreamble
		cs.Data[0] = 0x80 // data content follows
		if group {
			cs.Data[0] |= 0x40
		}
		cs.Data[1] = byte(len(blocks) + 1 + i - 1)
		put24(cs.Data[2:], dst)
		put24(cs.Data[5:], src)
		dmr.EncodeCSBK(cs, b.Data[:])
		dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTCSBK)
		dmr.SetSync(b.Data[:], dmr.SyncBSData)
		out = append(out, b)
	}
	h := dmrdata.HeaderInfo{DPF: 2, SAP: dmrdata.SAPIP, Group: group, Src: src, Dst: dst,
		BlocksToFollow: uint8(len(blocks)), PadOctets: pad, FullMessage: true}
	hb := mk(dmr.DTDataHeader)
	dmr.EncodeDataHeader(dataHeader(h), hb.Data[:])
	dmr.EncodeSlotType(hb.Data[:], c.spec.CC, dmr.DTDataHeader)
	dmr.SetSync(hb.Data[:], dmr.SyncBSData)
	out = append(out, hb)
	for _, blk := range blocks {
		b := mk(dmr.DTRate12)
		var p [12]byte
		copy(p[:], blk)
		dmr.EncodeRate12(p, b.Data[:])
		dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTRate12)
		dmr.SetSync(b.Data[:], dmr.SyncBSData)
		out = append(out, b)
	}
	return out, nil
}

func (e *Engine) sendDataResponseLocked(c *channel, req dmrdata.HeaderInfo) {
	resp := dmrdata.BuildResponseACK(req)
	resp.Src, resp.Dst = req.Dst, req.Src
	b := Burst{Channel: c.spec.ID, Src: resp.Src, Dst: resp.Dst, Private: true, DT: dmr.DTDataHeader,
		StreamID: newStreamID(), Origin: "dispatcher"}
	dmr.EncodeDataHeader(dataHeader(resp), b.Data[:])
	dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTDataHeader)
	dmr.SetSync(b.Data[:], dmr.SyncBSData)
	// Responses go out immediately: the radio is waiting for them.
	if c.spec.Send != nil {
		_ = c.spec.Send(b)
	}
}

// sendCSBKLocked sends a CSBK, preceded by CSBK-content preambles that wake
// radios in battery-save mode.
func (e *Engine) sendCSBKLocked(c *channel, cs dmr.CSBK, dst uint32, preambles int) {
	stream := newStreamID()
	mk := func(x dmr.CSBK) Burst {
		b := Burst{Channel: c.spec.ID, Src: e.cfg.DispatcherID, Dst: dst, Private: true, DT: dmr.DTCSBK,
			StreamID: stream, Origin: "dispatcher"}
		dmr.EncodeCSBK(x, b.Data[:])
		dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTCSBK)
		dmr.SetSync(b.Data[:], dmr.SyncBSData)
		return b
	}
	var out []Burst
	for i := preambles; i > 0; i-- {
		var p dmr.CSBK
		p.LB = true
		p.Opcode = csbkPreamble
		p.Data[0] = 0x00 // CSBK content follows
		p.Data[1] = byte(i)
		put24(p.Data[2:], dst)
		put24(p.Data[5:], e.cfg.DispatcherID)
		out = append(out, mk(p))
	}
	e.queueLocked(c, append(out, mk(cs)))
}

// ackEmergencyAlarmLocked answers a MOTOTRBO emergency alarm as the
// acknowledging supervisor would (the radio retries until acked):
// opcode 0x20, FID 0x10, byte 2 = 0x80 | 0x27 (acknowledged service),
// bytes 4-6 = radio in emergency, 7-9 = acknowledger. Sent immediately.
func (e *Engine) ackEmergencyAlarmLocked(c *channel, radio uint32) {
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = csbkAck
	cs.FID = fidMotorola
	cs.Data[0] = 0x80 | csbkCallEmergency
	put24(cs.Data[2:], radio)
	put24(cs.Data[5:], e.cfg.DispatcherID)
	b := Burst{Channel: c.spec.ID, Src: e.cfg.DispatcherID, Dst: radio, Private: true, DT: dmr.DTCSBK,
		StreamID: newStreamID(), Origin: "dispatcher"}
	dmr.EncodeCSBK(cs, b.Data[:])
	dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTCSBK)
	dmr.SetSync(b.Data[:], dmr.SyncBSData)
	if c.spec.Send != nil {
		_ = c.spec.Send(b)
	}
	e.log.Info("emergency alarm acknowledged on air", "radio", radio)
}

// queueLocked sends bursts now if the channel is free, else queues them.
func (e *Engine) queueLocked(c *channel, bursts []Burst) {
	c.pending = append(c.pending, bursts...)
	if dataMayGo(c) && !e.radioBusyLocked(c) {
		e.flushPendingLocked(c)
	}
}

func (e *Engine) flushPendingLocked(c *channel) {
	if c.spec.Send == nil {
		c.pending = nil
		return
	}
	for _, b := range c.pending {
		if err := c.spec.Send(b); err != nil {
			e.log.Warn("send data", "channel", c.spec.ID, "err", err)
			break
		}
	}
	c.pending = nil
}

func put24(b []byte, v uint32) { b[0], b[1], b[2] = byte(v>>16), byte(v>>8), byte(v) }

func newStreamID() uint32 {
	var b [4]byte
	id := store.NewID()
	copy(b[:], id[:4])
	v := binary.BigEndian.Uint32(b[:]) ^ uint32(time.Now().UnixNano())
	if v == 0 {
		v = 1
	}
	return v
}

// guessPort identifies the service of a compressed-header datagram whose
// vendor port ID is not mapped, by trying the parsers.
func guessPort(b []byte) uint16 {
	if p, err := dmrdata.ParseBMS(b); err == nil && (p.Type == dmrdata.BMSRegistration && len(b) >= 15 || p.Type == dmrdata.BMSQueryReply) {
		return dmrdata.PortBMS
	}
	if a, err := dmrdata.ParseARS(b); err == nil && (a.Kind == "register" || a.Kind == "deregister") {
		return portARS
	}
	if t, err := dmrdata.ParseTMS(b); err == nil && (t.Kind == "text" && t.Text != "" || t.Kind == "ack") {
		return portTMS
	}
	if r, err := dmrdata.ParseLRRP(b); err == nil && r.Kind != "unknown" && !r.Truncated {
		return portLRRP
	}
	if a, err := dmrdata.ParseARS(b); err == nil && a.Kind != "" {
		return portARS
	}
	return 0
}

// dataMayGo: queued data may be sent when the channel is idle or in a hang
// period that no dispatcher owns.
func dataMayGo(c *channel) bool {
	return c.state == "idle" || c.state == "hang" && c.owner == "" && c.call == nil
}

// ackCallAlertLocked confirms a call alert addressed to the dispatcher so the
// radio shows success: opcode 0x20, byte 2 = 0x80 | 0x1F, bytes 4-6 = caller,
// 7-9 = the alerted ID (us). Sent immediately.
func (e *Engine) ackCallAlertLocked(c *channel, caller uint32) {
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = csbkAck
	cs.FID = fidMotorola
	cs.Data[0] = 0x80 | csbkCallAlert
	put24(cs.Data[2:], caller)
	put24(cs.Data[5:], e.cfg.DispatcherID)
	b := Burst{Channel: c.spec.ID, Src: e.cfg.DispatcherID, Dst: caller, Private: true, DT: dmr.DTCSBK,
		StreamID: newStreamID(), Origin: "dispatcher"}
	dmr.EncodeCSBK(cs, b.Data[:])
	dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTCSBK)
	dmr.SetSync(b.Data[:], dmr.SyncBSData)
	if c.spec.Send != nil {
		_ = c.spec.Send(b)
	}
}

// answerRadioCheckLocked answers a radio check addressed to the dispatcher
// ID the way a radio does: the request frame returned with byte 3 = 0x80.
// Sent immediately, the checking radio waits only briefly.
func (e *Engine) answerRadioCheckLocked(c *channel, req dmr.CSBK, checker uint32) {
	cs := req
	cs.LB = true
	cs.Data[1] = 0x80
	b := Burst{Channel: c.spec.ID, Src: e.cfg.DispatcherID, Dst: checker, Private: true, DT: dmr.DTCSBK,
		StreamID: newStreamID(), Origin: "dispatcher"}
	dmr.EncodeCSBK(cs, b.Data[:])
	dmr.EncodeSlotType(b.Data[:], c.spec.CC, dmr.DTCSBK)
	dmr.SetSync(b.Data[:], dmr.SyncBSData)
	if c.spec.Send != nil {
		_ = c.spec.Send(b)
	}
	e.log.Info("radio check answered", "radio", checker)
}

func (e *Engine) inboundAlertLocked(c *channel, caller uint32) {
	now := time.Now().UTC()
	m := model.Message{ID: store.NewID(), Kind: "alert", Direction: "in", Src: caller, Dst: e.cfg.DispatcherID,
		Text: "Call alert", State: "received", TS: now, Updated: now, Channel: c.spec.ID}
	e.st.SaveMessage(m)
	e.emitLocked("message", m)
	e.log.Info("call alert received", "from", caller)
}

func (e *Engine) callAlertAckLocked(radio uint32) {
	for _, pc := range e.cmds {
		if pc.cmd.Type == "call_alert" && pc.cmd.Target == radio {
			e.finishCmdLocked(pc, "acked", map[string]any{"rttMs": time.Since(pc.sentAt).Milliseconds()})
			e.st.SetOnline(radio, true)
			e.emitSubscriber(radio)
			return
		}
	}
}

// isJobTicketText reports a job ticket sent as a text message: a TMS whose
// text starts with "<JTS>".
func isJobTicketText(b []byte) bool {
	t, err := dmrdata.ParseTMS(b)
	return err == nil && strings.HasPrefix(t.Text, "<JTS>")
}
