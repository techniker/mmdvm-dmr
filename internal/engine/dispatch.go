package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// ---- emergencies ----

func (e *Engine) raiseEmergencyLocked(radio uint32, channel, kind string) {
	if radio == 0 {
		return
	}
	if em, ok := e.emerg[radio]; ok && em.State != "cleared" {
		return // already latched
	}
	now := time.Now().UTC()
	em := &model.Emergency{ID: store.NewID(), Radio: radio, Channel: channel, State: "active", Kind: kind, Started: now}
	em.Callsign, _ = e.lookupName(radio)
	if sub, ok := e.st.Subscriber(radio); ok && sub.Position != nil {
		em.Position = sub.Position
	}
	e.emerg[radio] = em
	e.st.SaveEmergency(*em)
	e.st.Audit("radio", "emergency", fmtID(radio), kind)
	e.log.Warn("EMERGENCY", "radio", radio, "kind", kind, "channel", channel)
	e.emitLocked("emergency", *em)
	// Ask for a fresh position right away.
	if c, ok := e.chans[channel]; ok {
		e.lrrpSeq++
		e.sendUDPLocked(c, radio, false, portLRRP, dmrdata.BuildLRRPImmediate([]byte(fmt.Sprintf("e%d", e.lrrpSeq))))
	}
}

// Emergencies lists emergencies (active only if requested).
func (e *Engine) Emergencies(active bool) ([]model.Emergency, error) { return e.st.Emergencies(active) }

// AckEmergency marks an emergency acknowledged by an operator.
func (e *Engine) AckEmergency(id, user string) (model.Emergency, error) {
	return e.updateEmergency(id, user, "acked")
}

// ClearEmergency closes an emergency.
func (e *Engine) ClearEmergency(id, user string) (model.Emergency, error) {
	return e.updateEmergency(id, user, "cleared")
}

func (e *Engine) updateEmergency(id, user, state string) (model.Emergency, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var em *model.Emergency
	for _, v := range e.emerg {
		if v.ID == id {
			em = v
		}
	}
	if em == nil {
		return model.Emergency{}, errors.New("no such active emergency")
	}
	now := time.Now().UTC()
	wasUnacked := em.AckedAt == nil
	switch state {
	case "acked":
		if em.State == "active" {
			em.State, em.AckedAt, em.AckedBy = "acked", &now, user
		}
	case "cleared":
		if em.AckedAt == nil {
			em.AckedAt, em.AckedBy = &now, user
		}
		em.State, em.ClearedAt, em.ClearedBy = "cleared", &now, user
		delete(e.emerg, em.Radio)
	}
	// Operator acknowledgement (or clear) is what stops the radio's alarm
	// retries: send the on-air acknowledgement now.
	if wasUnacked && em.Kind == "alarm" && e.cfg.EmergencyAutoAck && e.cfg.DispatcherID != 0 {
		if c, ok := e.chans[em.Channel]; ok {
			e.ackEmergencyAlarmLocked(c, em.Radio)
		}
	}
	e.st.SaveEmergency(*em)
	e.st.Audit(user, "emergency_"+state, fmtID(em.Radio), em.ID)
	e.emitLocked("emergency", *em)
	return *em, nil
}

// ActiveEmergency reports whether any emergency is latched (for LEDs/display).
func (e *Engine) ActiveEmergency() (model.Emergency, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, em := range e.emerg {
		if em.State != "cleared" {
			return *em, true
		}
	}
	return model.Emergency{}, false
}

// ---- text messages ----

type outMessage struct {
	msg      model.Message
	seq      uint8
	sentAt   time.Time
	channels []string
}

func (e *Engine) inboundTextLocked(c *channel, src, dst uint32, group bool, text string) {
	now := time.Now().UTC()
	m := model.Message{ID: store.NewID(), Direction: "in", Src: src, Dst: dst, Group: group, Text: text,
		State: "received", TS: now, Updated: now, Channel: c.spec.ID}
	e.st.SaveMessage(m)
	e.touchSubscriber(src, c.spec.ID, now)
	e.emitLocked("message", m)
}

// SendMessage queues a TMS text message.
func (e *Engine) SendMessage(dst uint32, group bool, text, user string) (model.Message, error) {
	text = strings.TrimSpace(text)
	if dst == 0 || text == "" {
		return model.Message{}, errors.New("destination and text required")
	}
	if len([]rune(text)) > 140 {
		return model.Message{}, errors.New("text longer than 140 characters")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.DispatcherID == 0 {
		return model.Message{}, errors.New("dispatcher DMR ID not configured")
	}
	now := time.Now().UTC()
	m := model.Message{ID: store.NewID(), Direction: "out", Src: e.cfg.DispatcherID, Dst: dst, Group: group,
		Text: text, State: "queued", TS: now, Updated: now, Dispatcher: user}
	e.tmsSeq = (e.tmsSeq + 1) & 0x1F
	om := &outMessage{msg: m, seq: e.tmsSeq}
	e.msgs[m.ID] = om
	e.transmitMessageLocked(om)
	e.st.SaveMessage(om.msg)
	e.emitLocked("message", om.msg)
	e.st.Audit(user, "message", fmtID(dst), text)
	return om.msg, nil
}

func (e *Engine) transmitMessageLocked(om *outMessage) {
	targets := e.dataTargetLocked(om.msg.Dst, om.msg.Group)
	if len(targets) == 0 {
		om.msg.State = "queued"
		return
	}
	payload := dmrdata.BuildTMSText(om.msg.Text, om.seq, !om.msg.Group)
	for _, c := range targets {
		e.sendUDPLocked(c, om.msg.Dst, om.msg.Group, portTMS, payload)
		om.channels = append(om.channels, c.spec.ID)
	}
	om.msg.Attempts++
	om.sentAt = time.Now()
	om.msg.State = "sent"
	if om.msg.Group {
		om.msg.State = "delivered" // no acknowledgement for group texts
		delete(e.msgs, om.msg.ID)
	}
	om.msg.Updated = time.Now().UTC()
}

func (e *Engine) tmsAckLocked(src uint32, seq uint8) {
	for id, om := range e.msgs {
		if om.msg.Dst == src && om.seq == seq&0x1F {
			om.msg.State = "delivered"
			om.msg.Updated = time.Now().UTC()
			e.st.SaveMessage(om.msg)
			e.emitLocked("message", om.msg)
			delete(e.msgs, id)
			return
		}
	}
}

func (e *Engine) tickMessagesLocked(now time.Time) {
	for id, om := range e.msgs {
		if om.msg.State == "queued" {
			e.transmitMessageLocked(om)
			if om.msg.State != "queued" {
				e.st.SaveMessage(om.msg)
				e.emitLocked("message", om.msg)
			}
			continue
		}
		if now.Sub(om.sentAt) < 20*time.Second {
			continue
		}
		if om.msg.Attempts >= 3 {
			om.msg.State = "failed"
			om.msg.Updated = now.UTC()
			e.st.SaveMessage(om.msg)
			e.emitLocked("message", om.msg)
			delete(e.msgs, id)
			continue
		}
		e.transmitMessageLocked(om)
		e.st.SaveMessage(om.msg)
		e.emitLocked("message", om.msg)
	}
}

// ---- commands (radio check, location) ----

type pendingCmd struct {
	cmd     model.Command
	reqID   string
	sentAt  time.Time
	timeout time.Duration
}

// SendCommand starts a radio command.
func (e *Engine) SendCommand(typ string, target uint32, params map[string]any, user string) (model.Command, error) {
	if target == 0 {
		return model.Command{}, errors.New("target required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.DispatcherID == 0 {
		return model.Command{}, errors.New("dispatcher DMR ID not configured")
	}
	targets := e.dataTargetLocked(target, false)
	if len(targets) == 0 {
		return model.Command{}, errors.New("no channel available")
	}
	c := targets[0]
	switch typ {
	case "inhibit", "uninhibit", "remote_monitor":
		if err := e.controlTarget(target); err != nil {
			return model.Command{}, err
		}
	}
	now := time.Now().UTC()
	cmd := model.Command{ID: store.NewID(), Type: typ, Target: target, State: "sent", Params: params,
		TS: now, Updated: now, Dispatcher: user, Channel: c.spec.ID}
	pc := &pendingCmd{cmd: cmd, sentAt: time.Now(), timeout: 30 * time.Second}
	e.lrrpSeq++
	pc.reqID = fmt.Sprintf("c%d", e.lrrpSeq)
	switch typ {
	case "radio_check":
		var cs dmr.CSBK
		cs.LB = true
		cs.Opcode = csbkRadioCheck
		cs.FID = fidMotorola
		// Request: byte 3 = 0x00, bytes 4-6 = checker, 7-9 = checked radio.
		// The radio answers with the same frame and byte 3 = 0x80.
		put24(cs.Data[2:], e.cfg.DispatcherID)
		put24(cs.Data[5:], target)
		e.sendCSBKLocked(c, cs, target, e.cfg.DataPreambles)
		pc.timeout = 6 * time.Second
	case "locate":
		e.sendUDPLocked(c, target, false, portLRRP, dmrdata.BuildLRRPImmediate([]byte(pc.reqID)))
	case "locate_periodic":
		iv := 60
		if v, ok := params["intervalSec"].(float64); ok && v >= 5 {
			iv = int(v)
		}
		e.sendUDPLocked(c, target, false, portLRRP, dmrdata.BuildLRRPTriggeredPeriodic([]byte(pc.reqID), iv))
	case "call_alert":
		// Motorola call alert: bytes 4-6 = alerted radio, 7-9 = caller.
		var cs dmr.CSBK
		cs.LB = true
		cs.Opcode = csbkCallAlert
		cs.FID = fidMotorola
		put24(cs.Data[2:], target)
		put24(cs.Data[5:], e.cfg.DispatcherID)
		e.sendCSBKLocked(c, cs, target, e.cfg.DataPreambles)
		pc.timeout = 8 * time.Second
	case "inhibit":
		e.sendExtFunctionLocked(c, extInhibit, target)
		pc.timeout = 8 * time.Second
	case "uninhibit":
		e.sendExtFunctionLocked(c, extUninhibit, target)
		pc.timeout = 8 * time.Second
	case "remote_monitor":
		if e.cfg.RemoteMonitorFrame == "" {
			return model.Command{}, errors.New("no remote monitor frame configured (Settings, Dispatch)")
		}
		t, err := ParseCSBKTemplate(e.cfg.RemoteMonitorFrame)
		if err != nil {
			return model.Command{}, fmt.Errorf("remote monitor frame: %w", err)
		}
		// The radio answers by calling the dispatcher privately.
		e.expectMonitorLocked(target, e.cfg.DispatcherID, pc.sentAt.Add(monitorWindow))
		e.sendCSBKLocked(c, t.build(target, e.cfg.DispatcherID), target, e.cfg.DataPreambles)
		pc.timeout = 15 * time.Second
	case "battery":
		e.requestBatteryLocked(c, target)
		pc.timeout = 45 * time.Second
	case "locate_stop":
		e.sendUDPLocked(c, target, false, portLRRP, dmrdata.BuildLRRPStop([]byte(pc.reqID)))
		pc.timeout = 10 * time.Second
	default:
		return model.Command{}, errors.New("unknown command type")
	}
	e.cmds[cmd.ID] = pc
	e.st.SaveCommand(cmd)
	e.st.Audit(user, "command_"+typ, fmtID(target), "")
	e.emitLocked("command", cmd)
	return cmd, nil
}

func (e *Engine) finishCmdLocked(pc *pendingCmd, state string, result any) {
	pc.cmd.State = state
	pc.cmd.Result = result
	pc.cmd.Updated = time.Now().UTC()
	e.st.SaveCommand(pc.cmd)
	e.emitLocked("command", pc.cmd)
	delete(e.cmds, pc.cmd.ID)
}

func (e *Engine) radioCheckAnswerLocked(radio uint32) {
	for _, pc := range e.cmds {
		if pc.cmd.Type == "radio_check" && pc.cmd.Target == radio {
			e.finishCmdLocked(pc, "acked", map[string]any{"rttMs": time.Since(pc.sentAt).Milliseconds()})
			e.st.SetOnline(radio, true)
			e.emitSubscriber(radio)
			return
		}
	}
}

func (e *Engine) lrrpResultLocked(src uint32, r dmrdata.LRRPReport) {
	for _, pc := range e.cmds {
		if pc.cmd.Target != src || !strings.HasPrefix(pc.cmd.Type, "locate") {
			continue
		}
		if len(r.RequestID) > 0 && string(r.RequestID) != pc.reqID {
			continue
		}
		res := map[string]any{"kind": r.Kind, "result": r.Result, "resultText": dmrdata.LRRPResultText(r.Result)}
		if r.HasPos {
			res["lat"], res["lon"] = r.Lat, r.Lon
		}
		state := "acked"
		switch {
		case r.HasPos, !r.HasResult, r.Result == 0, r.Result == 0x16:
			// position, plain acknowledgement, or trigger already active
		case r.Result == 0x10 || r.Result == 0x200:
			state = "failed" // radio answered, but has no GPS fix yet
		default:
			state = "failed"
		}
		e.finishCmdLocked(pc, state, res)
		return
	}
}

func (e *Engine) tickCommandsLocked(now time.Time) {
	for _, pc := range e.cmds {
		// Still waiting for a free channel: the radio cannot answer yet.
		if c, ok := e.chans[pc.cmd.Channel]; ok && len(c.pending) > 0 {
			pc.sentAt = now
			if pc.cmd.Type == "remote_monitor" {
				e.expectMonitorLocked(pc.cmd.Target, e.cfg.DispatcherID, now.Add(monitorWindow))
			}
			continue
		}
		if now.Sub(pc.sentAt) > pc.timeout {
			e.finishCmdLocked(pc, "timeout", nil)
		}
	}
}
