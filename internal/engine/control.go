package engine

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
)

// Motorola extended functions: byte 3 of CSBK 0x24 (FID 0x10). Bytes 4-6 =
// sender, 7-9 = target radio; the radio returns the frame with bit 7 of
// byte 3 set.
const (
	extCheck        = 0x00
	extUninhibit    = 0x7E
	extInhibit      = 0x7F
	extAnswer       = 0x80
	extCheckAck     = extCheck | extAnswer
	extUninhibitAck = extUninhibit | extAnswer
	extInhibitAck   = extInhibit | extAnswer
)

// maxRadioID is the highest individual DMR address (TS 102 361-1 Annex A);
// above it are gateways and the all-call IDs.
const maxRadioID = 0xFFFCDF

// controlTarget rejects targets that would reach anything but one radio.
func (e *Engine) controlTarget(target uint32) error {
	if target == 0 || target > maxRadioID {
		return fmt.Errorf("target must be a single radio (1..%d)", maxRadioID)
	}
	if target == e.cfg.DispatcherID {
		return errors.New("target is the dispatcher itself")
	}
	return nil
}

// CSBKTemplate is a CSBK whose radio addresses are filled in when it is sent.
type CSBKTemplate struct {
	frame          [10]byte
	target, sender int // byte offset of the 24-bit addresses
}

// ParseCSBKTemplate reads the 10 CSBK bytes (without CRC) as hex, with TTTTTT
// for the target radio and SSSSSS for the sender. Spaces are ignored. The
// addresses stand in bytes 4-6 and 7-9, in either order.
func ParseCSBKTemplate(s string) (CSBKTemplate, error) {
	var t CSBKTemplate
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	if len(s) != 20 {
		return t, fmt.Errorf("frame must have 20 characters (10 bytes), has %d", len(s))
	}
	switch s[8:] {
	case "TTTTTTSSSSSS":
		t.target, t.sender = 4, 7
	case "SSSSSSTTTTTT":
		t.target, t.sender = 7, 4
	default:
		return t, errors.New("frame must end with TTTTTTSSSSSS or SSSSSSTTTTTT (target and sender ID)")
	}
	head, err := hex.DecodeString(s[:8])
	if err != nil {
		return t, errors.New("the first 8 characters of the frame must be hex digits")
	}
	copy(t.frame[:], head)
	cs := dmr.ParseCSBK(t.frame)
	if cs.FID != fidMotorola {
		return t, errors.New("only Motorola frames (second byte 10) are supported")
	}
	// Guard against frames that do something else, above all disabling radios.
	switch cs.Opcode {
	case csbkRadioCheck:
		switch cs.Data[1] {
		case extCheck, extUninhibit, extInhibit, extCheckAck, extUninhibitAck, extInhibitAck:
			return t, errors.New("this is a radio check, inhibit or uninhibit frame")
		}
	case csbkCallEmergency, csbkPreamble, csbkAck, csbkCallAlert:
		return t, errors.New("this is an emergency, preamble, acknowledgement or call alert frame")
	}
	return t, nil
}

func (t CSBKTemplate) build(target, sender uint32) dmr.CSBK {
	b := t.frame
	put24(b[t.target:], target)
	put24(b[t.sender:], sender)
	return dmr.ParseCSBK(b)
}

func (e *Engine) sendExtFunctionLocked(c *channel, fn byte, target uint32) {
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = csbkRadioCheck
	cs.FID = fidMotorola
	cs.Data[1] = fn
	put24(cs.Data[2:], e.cfg.DispatcherID)
	put24(cs.Data[5:], target)
	e.sendCSBKLocked(c, cs, target, e.cfg.DataPreambles)
}

// inhibitAnswerLocked records a radio's confirmation that it is now disabled
// or enabled, whoever asked for it.
func (e *Engine) inhibitAnswerLocked(radio uint32, inhibited bool) {
	typ := "uninhibit"
	if inhibited {
		typ = "inhibit"
	}
	if radio == 0 || radio > maxRadioID {
		return
	}
	e.st.SetInhibited(radio, inhibited)
	e.st.Audit("radio", typ+"_confirmed", fmtID(radio), "")
	e.log.Info("radio confirmed "+typ, "radio", radio)
	e.finishCommandsLocked(typ, radio)
	e.emitSubscriber(radio)
}

// finishCommandsLocked marks the pending commands of a type as answered.
func (e *Engine) finishCommandsLocked(typ string, radio uint32) {
	for _, pc := range e.cmds {
		if pc.cmd.Type == typ && pc.cmd.Target == radio {
			e.finishCmdLocked(pc, "acked", map[string]any{"rttMs": time.Since(pc.sentAt).Milliseconds()})
		}
	}
}

// logCSBK notes signalling that is not understood, with the whole frame, so
// that a log is enough to add support for it.
func (e *Engine) logCSBK(cs dmr.CSBK, origin string) {
	if origin == "dispatcher" {
		return
	}
	b := cs.Bytes()
	args := []any{"opcode", fmt.Sprintf("0x%02X", cs.Opcode), "frame", fmt.Sprintf("%X", b[:]),
		"id1", cs.Dst(), "id2", cs.Src()}
	if cs.FID == 0 {
		e.log.Debug("unknown signalling", args...)
		return
	}
	e.log.Info("unknown signalling", args...)
}
