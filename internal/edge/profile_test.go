package edge

import "testing"

func TestModemProfiles(t *testing.T) {
	c := Defaults()
	p := c.Modem
	p.Port, p.Speed, p.ResetPin = "/dev/ttyUSB9", 9600, 5
	p.RXFrequency, p.TXFrequency, p.TXOffset, p.TXSync = 450850000, 450850000, -700, "direct"

	m := c.Modem.WithRF(p)
	if m.RXFrequency != 450850000 || m.TXOffset != -700 || m.TXSync != "direct" {
		t.Fatalf("RF fields not taken: %+v", m)
	}
	if m.Port != c.Modem.Port || m.Speed != c.Modem.Speed || m.ResetPin != c.Modem.ResetPin {
		t.Fatalf("hardware fields changed: %+v", m)
	}

	c.ModemProfiles = []ModemProfile{{Name: "Site A", Modem: p}, {Name: "site a ", Modem: p}}
	if c.Validate() == nil {
		t.Fatal("duplicate names accepted")
	}
	c.ModemProfiles = []ModemProfile{{Name: "Site A", Modem: p}, {Name: "", Modem: p}}
	if c.Validate() == nil {
		t.Fatal("empty name accepted")
	}
	bad := p
	bad.RXFrequency = 450850
	c.ModemProfiles = []ModemProfile{{Name: "Site A", Modem: p}, {Name: "kHz", Modem: bad}}
	if c.Validate() == nil {
		t.Fatal("bad frequency accepted")
	}
	c.ModemProfiles = []ModemProfile{{Name: "Site A", Modem: p}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
