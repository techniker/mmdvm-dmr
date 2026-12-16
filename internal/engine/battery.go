package engine

import (
	"math/rand"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
	"sixtopia.net/mmdvm-dmr/internal/model"
)

// IMPRES over-the-air battery management state per radio.
type bmsState struct {
	registered bool
	serial     string
	reqID      uint16
	lastQuery  time.Time
	lastReply  time.Time
}

func (e *Engine) bmsLocked(c *channel, pkt dmrdata.Packet, u dmrdata.UDP, p dmrdata.BMSPacket) {
	radio := pkt.Src
	st := e.bms[radio]
	if st == nil {
		st = &bmsState{}
		e.bms[radio] = st
	}
	now := time.Now().UTC()
	switch p.Type {
	case dmrdata.BMSRegistration:
		e.replyUDPLocked(c, pkt, u, dmrdata.BuildBMSRegAck(p.RegID))
		st.registered, st.serial = true, p.Serial
		if p.Code == 0x01 {
			e.setBatteryLocked(radio, model.Battery{Status: "non-IMPRES battery", TS: now})
			return
		}
		e.queryBatteryLocked(c, radio, st)
	case dmrdata.BMSQueryReply:
		st.lastReply = time.Now()
		b := model.Battery{Status: dmrdata.BMSStatusText[p.Status], Serial: st.serial, TS: now}
		if p.Status == 0 {
			b.Percent, b.Voltage, b.TempC = p.Percent, p.Voltage, p.TempC
		}
		if p.Status == 0x06 || p.Status == 0x05 {
			st.registered = false // radio lost our registration: rediscover
			e.sendUDPLocked(c, radio, false, dmrdata.PortBMS, dmrdata.BuildBMSDiscovery())
		}
		e.setBatteryLocked(radio, b)
		e.batteryResultLocked(radio, b)
	}
}

func (e *Engine) queryBatteryLocked(c *channel, radio uint32, st *bmsState) {
	st.reqID = uint16(rand.Intn(0x7FFF) + 1)
	st.lastQuery = time.Now()
	e.sendUDPLocked(c, radio, false, dmrdata.PortBMS, dmrdata.BuildBMSQuery(st.reqID))
}

func (e *Engine) setBatteryLocked(radio uint32, b model.Battery) {
	if old, ok := e.st.Subscriber(radio); ok && old.Battery != nil && b.Serial == "" {
		b.Serial = old.Battery.Serial
	}
	e.st.SetBattery(radio, b)
	e.emitSubscriber(radio)
}

// tickBatteryLocked polls registered batteries at the configured interval.
func (e *Engine) tickBatteryLocked(now time.Time) {
	if e.cfg.BatteryPoll <= 0 {
		return
	}
	for radio, st := range e.bms {
		if !st.registered || now.Sub(st.lastQuery) < e.cfg.BatteryPoll {
			continue
		}
		targets := e.dataTargetLocked(radio, false)
		if len(targets) == 0 {
			continue
		}
		e.queryBatteryLocked(targets[0], radio, st)
	}
}

// requestBatteryLocked serves the "battery" command.
func (e *Engine) requestBatteryLocked(c *channel, radio uint32) {
	st := e.bms[radio]
	if st == nil || !st.registered {
		e.sendUDPLocked(c, radio, false, dmrdata.PortBMS, dmrdata.BuildBMSDiscovery())
		return
	}
	e.queryBatteryLocked(c, radio, st)
}

func (e *Engine) batteryResultLocked(radio uint32, b model.Battery) {
	for _, pc := range e.cmds {
		if pc.cmd.Type == "battery" && pc.cmd.Target == radio {
			state := "acked"
			if b.Percent == nil && b.Status != "ok" {
				state = "failed"
			}
			e.finishCmdLocked(pc, state, b)
			return
		}
	}
}
