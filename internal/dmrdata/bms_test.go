package dmrdata

import (
	"encoding/hex"
	"testing"
)

// Vectors captured from a DP4801e (node-dmr-lib dumps).
func TestBMSRegistrationHash(t *testing.T) {
	cases := map[string]string{
		"02f9d1e119db858795c2d6022f3f082343e3010050": "0302161fa8",
		"02f9d1e119db858795c2d6026f7c6ceecd09020050": "030273cc24",
		"02f9d1e119db858795c2d602256875f362e0010050": "03026c9442",
		"02f9d1e119db858795c2d602d08c8e23b7e4010050": "03029b20b9",
		"02f9d1e119db858795c2d601b98b30":             "0302daf3fe",
	}
	for reg, want := range cases {
		b, _ := hex.DecodeString(reg)
		p, err := ParseBMS(b)
		if err != nil || p.Type != BMSRegistration {
			t.Fatalf("%s: %v", reg, err)
		}
		if got := hex.EncodeToString(BuildBMSRegAck(p.RegID)); got != want {
			t.Errorf("%s: ack %s want %s", reg, got, want)
		}
	}
}

func TestBMSQueryReply(t *testing.T) {
	dyn, _ := hex.DecodeString("05529500737a84020050ea0759a90501c827153a6464646464646464646440902100280704802903c0146a01490021001b0011000600050016000d0013001d0028000e0009001800180022002d0048002c00302752d07305210464")
	p, err := ParseBMS(dyn)
	if err != nil || p.Status != 0 || p.Percent == nil || *p.Percent != 100 {
		t.Fatalf("dynamic %+v %v", p, err)
	}
	if *p.Voltage < 8.0 || *p.Voltage > 8.5 || *p.TempC < 15 || *p.TempC > 30 {
		t.Fatalf("implausible voltage %.3f / temp %.2f", *p.Voltage, *p.TempC)
	}
	full, _ := hex.DecodeString("05408800737a8402005003504d4e4e34353434410000005c348a06481053c7ea0759a90501c827153a646464646464646464644090210028070480250358156a01490021001b0011000600050016000d0013001d0028000e0009001800180022002d0048002c003027531a7505210464")
	q, err := ParseBMS(full)
	if err != nil || q.Percent == nil || *q.Percent != 100 || *q.Voltage < 8.0 || *q.Voltage > 8.5 {
		t.Fatalf("static+dynamic %+v %v", q, err)
	}
	low, _ := hex.DecodeString("056a5900737a84020050ea0754a90501b02717246464646464646464646460932100280704801703f0166901480021001b0011000600050016000d0013001d0028000e0009001800180022002d0047002c0030276b3d71051e045f")
	r, _ := ParseBMS(low)
	if *r.Percent != 0x5f {
		t.Fatalf("percent %d", *r.Percent)
	}
	st, _ := hex.DecodeString("05632e07")
	s, _ := ParseBMS(st)
	if s.Status != 7 || BMSStatusText[s.Status] != "non-IMPRES battery" || s.Percent != nil {
		t.Fatalf("status %+v", s)
	}
	if hex.EncodeToString(BuildBMSQuery(0x9552)) != "045295010102" {
		t.Fatal("query encoding")
	}
}
