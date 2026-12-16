package dmrdata

import (
	"bytes"
	"encoding/hex"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func TestARS(t *testing.T) {
	cases := []struct {
		hex, kind string
		id        string
		check     func(ARS) bool
	}{
		{"0007F0200231310000", "register", "11", func(a ARS) bool { return a.Acknowledged && a.Priority && a.Control && a.Event == 1 }},
		{"000131", "deregister", "", nil},
		{"0010F5000231310939393939393939393900", "user_register", "11", func(a ARS) bool { return a.User == "999999999" && a.Password == "" }},
		{"0002BF01", "ack", "", func(a ARS) bool { return !a.Acknowledged && a.HasSecond && a.Second == 1 }},
		{"000174", "query", "", func(a ARS) bool { return a.Acknowledged && !a.MoreHeaders }},
		{"00013F", "ack", "", func(a ARS) bool { return !a.HasSecond }},
		{"00033F1080", "ack", "", nil},
	}
	for _, c := range cases {
		a, err := ParseARS(mustHex(t, c.hex))
		if err != nil {
			t.Fatalf("%s: %v", c.hex, err)
		}
		if a.Kind != c.kind || a.ID != c.id || (c.check != nil && !c.check(a)) {
			t.Errorf("%s: %+v", c.hex, a)
		}
	}
	golden := map[string][]byte{
		"0002bf01": BuildARSAck(1),
		"00013f":   BuildARSAck(0),
		"000174":   BuildARSQuery(),
		"0002ff00": BuildARSNack(0),
	}
	for want, got := range golden {
		if hex.EncodeToString(got) != want {
			t.Errorf("built %x, want %s", got, want)
		}
	}
	for _, bad := range []string{"", "00", "0005F0", "0001F0", "000102"} {
		if _, err := ParseARS(mustHex(t, bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTMS(t *testing.T) {
	msg := mustHex(t, "000DE001019544610068006F006A00")
	tm, err := ParseTMS(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tm.Kind != "text" || tm.Seq != 85 || !tm.AckRequested || tm.Text != "ahoj" || !bytes.Equal(tm.Address, []byte{1}) || tm.Encoding != TMSEncodingUCS2LE {
		t.Fatalf("%+v", tm)
	}
	if got := BuildTMSTextAddr("ahoj", 85, true, []byte{1}); !bytes.Equal(got, msg) {
		t.Fatalf("built %x, want %x", got, msg)
	}

	ack, err := ParseTMS(mustHex(t, "00049F009520"))
	if err != nil || ack.Kind != "ack" || ack.Seq != 53 {
		t.Fatalf("%+v %v", ack, err)
	}
	if got := hex.EncodeToString(BuildTMSAck(53)); got != "0004bf009520" {
		t.Fatalf("ack %s", got)
	}

	av, err := ParseTMS([]byte{0x00, 0x03, 0xD0, 0x00, 0x01})
	if err != nil || av.Kind != "availability" || av.Capability != 1 {
		t.Fatalf("%+v %v", av, err)
	}
	if a, err := ParseTMS([]byte{0x00, 0x02, 0x1F, 0x00}); err != nil || a.Kind != "ack" || a.HasSeq {
		t.Fatalf("%+v %v", a, err)
	}

	for _, s := range []string{"", "Grüße 73 \U0001F4E1", "x"} {
		for _, seq := range []uint8{0, 5, 31, 32, 127} {
			p, err := ParseTMS(BuildTMSText(s, seq, seq%2 == 0))
			if err != nil || p.Text != s || p.Seq != seq || p.AckRequested != (seq%2 == 0) {
				t.Fatalf("round trip %q/%d: %+v %v", s, seq, p, err)
			}
			a, err := ParseTMS(BuildTMSAck(seq))
			if err != nil || a.Seq != seq || a.Kind != "ack" {
				t.Fatalf("ack round trip %d: %+v %v", seq, a, err)
			}
		}
	}
}

func TestMBXMLVarints(t *testing.T) {
	for _, c := range []struct {
		hex string
		v   uint32
	}{{"25", 0x25}, {"8120", 0xA0}, {"828F25", 0x87A5}, {"8757", 0x3D7}, {"00", 0}} {
		r := &mbReader{b: mustHex(t, c.hex)}
		if got := r.uintvar(); got != c.v || r.i != len(r.b) || r.err {
			t.Errorf("uintvar %s = %d", c.hex, got)
		}
		if !strings.EqualFold(hex.EncodeToString(putUintvar(c.v)), c.hex) {
			t.Errorf("putUintvar %d = %x", c.v, putUintvar(c.v))
		}
	}
	for _, c := range []struct {
		hex string
		v   int64
	}{{"65", -0x25}, {"C120", -0xA0}, {"25", 0x25}} {
		r := &mbReader{b: mustHex(t, c.hex)}
		if got, _ := r.sintvar(); got != c.v {
			t.Errorf("sintvar %s = %d", c.hex, got)
		}
	}
	for _, c := range []struct {
		hex    string
		v, eps float64
		signed bool
	}{
		{"2540", 37.5, 1e-9, false},
		{"812007", 160 + 7.0/128, 1e-9, false},
		{"81208757", 160 + 983.0/16384, 1e-9, false},
		{"6540", -37.5, 1e-9, true},
		{"C1208757", -160 - 983.0/16384, 1e-9, true},
		{"400a", -0.078125, 1e-9, true},
	} {
		r := &mbReader{b: mustHex(t, c.hex)}
		var got float64
		if c.signed {
			got = r.sfloatvar()
		} else {
			got = r.ufloatvar()
		}
		if !near(got, c.v, c.eps) {
			t.Errorf("float %s = %v, want %v", c.hex, got, c.v)
		}
	}
	if hex.EncodeToString(encodeLat(12.345345)) != "118ecd8d" || hex.EncodeToString(encodeLon(24.668866)) != "118ad47b" ||
		hex.EncodeToString(encodeLat(90)) != "7fffffff" {
		t.Fatal("lat/lon encoding")
	}
	if !near(decodeLat(encodeLat(-33.5)), -33.5, 1e-6) || !near(decodeLon(encodeLon(-70.25)), -70.25, 1e-6) {
		t.Fatal("southern/western round trip")
	}
	tm := time.Date(2003, 6, 30, 7, 30, 0, 0, time.UTC)
	if hex.EncodeToString(encodeInfoTime(tm)) != "1f4dbc7780" || !decodeInfoTime(encodeInfoTime(tm)).Equal(tm) {
		t.Fatal("info-time")
	}
}

func TestLRRPGolden(t *testing.T) {
	rid := mustHex(t, "2468ACE0")

	r, err := ParseLRRP(mustHex(t, "071A22042468ACE0341F4DBC778051118ECD8D118AD47B00636C0006"))
	if err != nil || r.Truncated || r.Kind != "immediate" || !bytes.Equal(r.RequestID, rid) {
		t.Fatalf("%+v %v", r, err)
	}
	if !r.HasPos || !near(r.Lat, 12.345345, 1e-6) || !near(r.Lon, 24.668866, 1e-6) ||
		r.RadiusM == nil || !near(*r.RadiusM, 0.7734375, 1e-9) ||
		r.SpeedKmh == nil || !near(*r.SpeedKmh, 6.0/128*3.6, 1e-9) ||
		r.Time == nil || !r.Time.Equal(time.Date(2003, 6, 30, 7, 30, 0, 0, time.UTC)) || r.Battery != nil {
		t.Fatalf("values %+v", r)
	}

	r, err = ParseLRRP(mustHex(t, "070C22042468ACE0390503515355"))
	if err != nil || !r.HasResult || r.Result != 5 || string(r.ResultInfo) != "QSU" || r.HasPos {
		t.Fatalf("error report %+v %v", r, err)
	}

	r, err = ParseLRRP(mustHex(t, "0D0F22042468ACE066118ECD8D118AD47B"))
	if err != nil || r.Kind != "triggered" || !r.HasPos || !near(r.Lat, 12.345345, 1e-6) {
		t.Fatalf("triggered %+v %v", r, err)
	}

	r, err = ParseLRRP(mustHex(t, "110722042468ACE038"))
	if err != nil || r.Kind != "stop_ack" || !r.HasResult || r.Result != 0 {
		t.Fatalf("stop answer %+v %v", r, err)
	}

	r, err = ParseLRRP(mustHex(t, "040E05054150434f22042468ACE05362"))
	if err != nil || r.Truncated || r.Kind != "immediate_request" || !bytes.Equal(r.RequestID, rid) {
		t.Fatalf("cdt request %+v %v", r, err)
	}

	for _, s := range []string{"1315232F341F4AD07B2E66474326660A4D56E46B0B5620", "1313232F341F99B20E87664728A1C70A38D29F561A"} {
		r, err = ParseLRRP(mustHex(t, s))
		if err != nil || r.Truncated || r.Kind != "unsolicited" || !r.HasPos || r.Time == nil || r.Heading == nil {
			t.Fatalf("unsolicited %s: %+v %v", s, r, err)
		}
	}

	triggered := []string{
		"0d162204c00000005148610c340ad0ecf70c126c003656a2",
		"0d1a22047fffffff69486109950ad0ecd28338156c000856a270400a",
		"0d162204c00000005148610be00ad0ecaa0b5b6c000956a2",
		"0d162204c00000005148610e0c0ad0ec0d0a736c001056a2",
		"0d1a22047fffffff6948610e0c0ad0ec0d8337606c001056a2704001",
		"0d162204c00000005148610b2b0ad0eca109796c000256a2",
		"0d1a22047fffffff6948610b4a0ad0ec9d833c516c000656a2704007",
		"0d162204c00000005148610b430ad0ec78083e6c000456a2",
		"0d162204c000000051486109b90ad0eb120a4e6c002556a2",
		"0d1a22047fffffff69486109b90ad0eb12833f656c002556a2704009",
		"0d162204c0000000514861096a0ad0ebdb091c6c000756a2",
		"0d1a22047fffffff69486108d70ad0ec15833f546c000456a2704005",
	}
	for _, s := range triggered {
		r, err = ParseLRRP(mustHex(t, s))
		if err != nil || r.Truncated || !r.HasPos || r.Heading == nil || *r.Heading != 324 || r.SpeedKmh == nil {
			t.Fatalf("%s: %+v %v", s, r, err)
		}
		if r.Lat < 50.8 || r.Lat > 51.0 || r.Lon < 15.2 || r.Lon > 15.3 {
			t.Fatalf("%s: position %v %v", s, r.Lat, r.Lon)
		}
	}
	r, _ = ParseLRRP(mustHex(t, triggered[1]))
	if r.Alt == nil || !near(*r.Alt, 440+21.0/128, 1e-9) || r.SpeedVrt == nil || !near(*r.SpeedVrt, -10.0/128, 1e-9) {
		t.Fatalf("altitude/vertical speed %+v", r)
	}
}

func TestLRRPBuilders(t *testing.T) {
	rid := mustHex(t, "2468ACE0")
	golden := map[string][]byte{
		"050822042468ace05162":   BuildLRRPImmediate(rid),
		"090922042468ace034313c": buildLRRPTriggered(rid, 60, false),
		"0f0622042468ace0":       BuildLRRPStop(rid),
	}
	for want, got := range golden {
		if hex.EncodeToString(got) != want {
			t.Errorf("built %x, want %s", got, want)
		}
	}
	for _, iv := range []int{1, 30, 127, 128, 3600, 86400} {
		r, err := ParseLRRP(BuildLRRPTriggeredPeriodic(rid, iv))
		if err != nil || r.Truncated || r.Kind != "triggered_request" || r.Interval == nil || int(*r.Interval) != iv || !bytes.Equal(r.RequestID, rid) {
			t.Fatalf("interval %d: %+v %v", iv, r, err)
		}
	}
	r, err := ParseLRRP(BuildLRRPStop([]byte{1}))
	if err != nil || r.Kind != "stop_request" || !bytes.Equal(r.RequestID, []byte{1}) {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestLRRPBestEffort(t *testing.T) {
	// Unknown token 0x7E after a valid position: position kept, Truncated set.
	b := mustHex(t, "0D1122042468ACE066118ECD8D118AD47B7E01")
	r, err := ParseLRRP(b)
	if err != nil || !r.HasPos || !r.Truncated || r.UnknownToken != 0x7E {
		t.Fatalf("%+v %v", r, err)
	}
	// Declared length longer than the data.
	r, err = ParseLRRP(mustHex(t, "0D3022042468ACE066118E"))
	if err != nil || !r.Truncated || r.HasPos {
		t.Fatalf("%+v %v", r, err)
	}
	for _, s := range []string{"", "0D", "0105AA", "1605000000"} {
		if _, err := ParseLRRP(mustHex(t, s)); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestHyteraLocation(t *testing.T) {
	l, err := ParseHyteraLocation(mustHex(t, "08a0020032000000010a2110dd0000413138333634383236313031354e343731382e383035314530313835342e34333837302e313132310b03"))
	if err != nil {
		t.Fatal(err)
	}
	if l.RequestID != 1 || l.RadioIP != [4]byte{10, 33, 16, 221} || l.Result != 0 || !l.Valid ||
		!near(l.Lat, 47.31341833, 1e-7) || !near(l.Lon, 18.90731167, 1e-7) ||
		!near(l.SpeedKmh, 0.1852, 1e-9) || l.Heading != 121 || l.Battery != nil ||
		l.Time == nil || !l.Time.Equal(time.Date(2015, 10, 26, 18, 36, 48, 0, time.UTC)) {
		t.Fatalf("%+v", l)
	}
	l, err = ParseHyteraLocation(mustHex(t, "08a002003200000003002337fb0000410000000000000000000000004e353030332e383737314530313432362e353330320000000000007003"))
	if err != nil || l.RequestID != 3 || IPToID(l.RadioIP) != 0x2337fb || !near(l.Lat, 50.06461833, 1e-7) || !near(l.Lon, 14.44217, 1e-7) || l.Time != nil || l.SpeedKmh != 0 {
		t.Fatalf("%+v %v", l, err)
	}
	req := BuildHyteraLocationRequest(1, RadioIP(1001, 10))
	h, err := ParseHDAP(req)
	if err != nil || !h.ChecksumOK || h.Opcode != HyteraLPStandardRequest || len(h.Payload) != 8 {
		t.Fatalf("%+v %v", h, err)
	}
	if _, err := ParseHyteraLocation(req); err == nil {
		t.Fatal("request parsed as report")
	}
}

func TestHDAPGolden(t *testing.T) {
	for _, s := range []string{
		"02040005006400000001c403",
		"0204800600000f690600012903",
		"02c910050002000101014f03",
		"0241080500006f0000007503",
		"91008000090a0000500000000e103103",
		"0980a10022000000010a01b2070a03640e4f004c004900560045005200200054004500530054007a03",
	} {
		b := mustHex(t, s)
		h, err := ParseHDAP(b)
		if err != nil || !h.ChecksumOK {
			t.Fatalf("%s: %+v %v", s, h, err)
		}
		if !bytes.Equal(BuildHDAP(h), b) {
			t.Fatalf("%s: rebuilt %x", s, BuildHDAP(h))
		}
	}
}

func TestHyteraText(t *testing.T) {
	msg := mustHex(t, "0980a10022000000010a01b2070a03640e4f004c004900560045005200200054004500530054007a03")
	m, err := ParseHyteraText(msg)
	if err != nil || m.Kind != "text" || m.Group || !m.Confirmed || m.RequestID != 1 || m.Text != "OLIVER TEST" ||
		m.Dst != [4]byte{10, 1, 178, 7} || m.Src != [4]byte{10, 3, 100, 14} {
		t.Fatalf("%+v %v", m, err)
	}
	if got := BuildHyteraText(1, m.Dst, m.Src, m.Text, false, true); !bytes.Equal(got, msg) {
		t.Fatalf("built %x", got)
	}
	ackB := mustHex(t, "0980a2000D000000010a01b2070a030000003103")
	a, err := ParseHyteraText(ackB)
	if err != nil || a.Kind != "ack" || a.Result != 0 || a.RequestID != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	if got := BuildHyteraTextAck(1, a.Dst, a.Src, 0); !bytes.Equal(got, ackB) {
		t.Fatalf("ack built %x", got)
	}
	o, err := ParseHyteraText(mustHex(t, "09c0a200120003000000020a01b2070a03000000010203e203"))
	if err != nil || o.Kind != "ack" || o.RequestID != 2 || !bytes.Equal(o.Option, []byte{1, 2, 3}) || o.Src != [4]byte{10, 3, 0, 0} {
		t.Fatalf("%+v %v", o, err)
	}
	g, err := ParseHyteraText(BuildHyteraText(9, RadioIP(1, 10), RadioIP(2, 10), "grp", true, false))
	if err != nil || !g.Group || g.Text != "grp" || g.Confirmed {
		t.Fatalf("%+v %v", g, err)
	}
}

func TestShortDataText(t *testing.T) {
	cases := []struct {
		f    uint8
		b    []byte
		want string
	}{
		{DDUTF16BE, encodeUTF16("Hallo", true), "Hallo"},
		{DDUTF16LE, encodeUTF16("Hallo", false), "Hallo"},
		{DDUTF16, append([]byte{0xFF, 0xFE}, encodeUTF16("ab", false)...), "ab"},
		{DDUTF8, []byte("äb\x00\x00"), "äb"},
		{DDISO88591, []byte{0x41, 0xE4}, "Aä"},
		{DDBCD, []byte{0x12, 0x3F}, "123"},
		{DD7Bit, []byte{0x83, 0x0C, 0x00}, "AC"},
		{DDUTF32BE, []byte{0, 0, 0, 'z'}, "z"},
	}
	for _, c := range cases {
		got, ok := DecodeShortDataText(c.f, c.b)
		if !ok || got != c.want {
			t.Errorf("format %d: %q %v, want %q", c.f, got, ok, c.want)
		}
	}
	if _, ok := DecodeShortDataText(DDBinary, []byte{1}); ok {
		t.Error("binary decoded as text")
	}
}

// Random and mutated inputs must never panic.
func TestParsersNoPanic(t *testing.T) {
	seeds := [][]byte{
		mustHex(t, "071A22042468ACE0341F4DBC778051118ECD8D118AD47B00636C0006"),
		mustHex(t, "0010F5000231310939393939393939393900"),
		mustHex(t, "000DE001019544610068006F006A00"),
		mustHex(t, crc32Vectors[1].data),
		mustHex(t, "0980a10022000000010a01b2070a03640e4f004c004900560045005200200054004500530054007a03"),
		mustHex(t, "08a0020032000000010a2110dd0000413138333634383236313031354e343731382e383035314530313835342e34333837302e313132310b03"),
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		var b []byte
		if i%2 == 0 {
			b = make([]byte, rng.Intn(80))
			rng.Read(b)
		} else {
			s := seeds[rng.Intn(len(seeds))]
			b = append([]byte(nil), s[:rng.Intn(len(s)+1)]...)
			for k := 0; k < 3 && len(b) > 0; k++ {
				b[rng.Intn(len(b))] = byte(rng.Intn(256))
			}
		}
		runAllParsers(b)
	}
}

func runAllParsers(b []byte) {
	ParseARS(b)
	ParseTMS(b)
	ParseLRRP(b)
	ParseIPv4UDP(b)
	ParseCompressedUDP(b, 1, 2)
	ParseHDAP(b)
	ParseHyteraLocation(b)
	ParseHyteraText(b)
	for f := uint8(0); f < 0x19; f++ {
		DecodeShortDataText(f, b)
	}
	for _, rate := range []uint8{Rate12, Rate34, Rate1} {
		n := BlockSize(rate)
		var blocks []Block
		for i := 0; i+n <= len(b); i += n {
			blocks = append(blocks, Block{Rate: rate, Payload: b[i : i+n]})
		}
		if len(blocks) > 0 {
			Reassemble(HeaderInfo{DPF: DPFConfirmed, PadOctets: b[0]}, blocks)
			Reassemble(HeaderInfo{DPF: DPFUnconfirmed, PadOctets: b[0] & 0x1F}, blocks)
		}
	}
}

func FuzzParsers(f *testing.F) {
	f.Add(mustHex(f, "0D1122042468ACE066118ECD8D118AD47B7E01"))
	f.Add(mustHex(f, "0002BF01"))
	f.Add(mustHex(f, "00049F009520"))
	f.Add(mustHex(f, "09c0a200120003000000020a01b2070a03000000010203e203"))
	f.Add(mustHex(f, "d6790062620003bf0007"))
	f.Fuzz(func(t *testing.T, b []byte) { runAllParsers(b) })
}
