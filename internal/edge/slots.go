package edge

import (
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

// Timeslot 1 on a simplex hat (Dual Capacity Direct Mode). Stock MMDVM_HS
// firmware detects the direct-mode sync of slot 2 only; the "-ts1" build in
// firmware/mmdvm_hs also detects slot 1 and reports those frames as slot 1.

// slotOneFirmware reports whether the hat firmware receives direct-mode slot 1.
func slotOneFirmware(description string) bool {
	return strings.Contains(description, "-ts1")
}

// checkSlotFirmware warns when slot 1 is enabled but the firmware cannot
// receive it (transmitting works with any firmware).
func (n *Node) checkSlotFirmware(m *mmdvm.Modem, mc ModemCfg) {
	desc := m.Status().Description
	if mc.Duplex || !hasSlot(mc, 1) || slotOneFirmware(desc) {
		n.slotWarn.Store("")
		return
	}
	w := "Timeslot 1 is enabled, but the hat firmware does not receive it: radios on slot 1 are heard only after flashing the -ts1 firmware (dmr-hat-flash mmdvm_hs_hat_fw-ts1.bin)."
	n.slotWarn.Store(w)
	n.log.Warn("timeslot 1 enabled, hat firmware cannot receive it", "firmware", desc)
}

// unusedSlot notes traffic on a timeslot that is not enabled (at most once a
// minute per slot), so radios on the wrong slot are easy to spot.
func (n *Node) unusedSlot(slot uint8) {
	now := time.Now().Unix()
	if last := n.unusedAt[slot].Load(); now-last < 60 {
		return
	}
	n.unusedAt[slot].Store(now)
	n.log.Info("traffic on a timeslot that is not enabled (modem.slots)", "slot", slot)
}
