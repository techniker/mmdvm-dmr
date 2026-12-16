package edge

import (
	"testing"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
)

func TestModemSlots(t *testing.T) {
	cases := []struct {
		m    ModemCfg
		want []uint8
	}{
		{ModemCfg{}, []uint8{2}},
		{ModemCfg{Slots: "2"}, []uint8{2}},
		{ModemCfg{Slots: "1"}, []uint8{1}},
		{ModemCfg{Slots: "both"}, []uint8{1, 2}},
		{ModemCfg{Duplex: true, Slots: "1"}, []uint8{1, 2}},
	}
	for _, c := range cases {
		got := modemSlots(c.m)
		if len(got) != len(c.want) || got[0] != c.want[0] {
			t.Fatalf("%+v: slots %v, want %v", c.m, got, c.want)
		}
	}
	if errs := validateModem(ModemCfg{Slots: "3", RXFrequency: 450e6, TXFrequency: 450e6}, "modem"); len(errs) != 1 {
		t.Fatalf("invalid slots accepted: %v", errs)
	}
	if !slotOneFirmware("MMDVM_HS_Hat-v1.5.2-ts1 20201108 14.7456MHz ADF7021 FW by CA6JAU") ||
		slotOneFirmware("MMDVM_HS_Hat-v1.5.2 20201108 14.7456MHz ADF7021 FW by CA6JAU GitID #89daa20") {
		t.Fatal("firmware detection")
	}
}

// Slot 1 on a simplex board carries the TDMA direct-mode sync of slot 1.
func TestSlotOneSync(t *testing.T) {
	for _, dt := range []dmr.DataType{dmr.DTVoiceSync, dmr.DTVoiceLCHeader} {
		var b engine.Burst
		b.DT = dt
		fixSync(&b, false, true, 1)
		want := dmr.SyncTDMA1Data
		if dt == dmr.DTVoiceSync {
			want = dmr.SyncTDMA1Voice
		}
		if got := dmr.DetectSync(b.Data[:]); got != want {
			t.Fatalf("%v: sync %v, want %v", dt, got, want)
		}
	}
}
