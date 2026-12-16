package dmr

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/rand"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func randBurst(r *rand.Rand) []byte {
	b := make([]byte, BurstLen)
	r.Read(b)
	return b
}

func TestSync(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for s := SyncBSVoice; s <= SyncTDMA2Data; s++ {
		b := randBurst(r)
		orig := append([]byte(nil), b...)
		SetSync(b, s)
		if got := DetectSync(b); got != s {
			t.Errorf("%v detected as %v", s, got)
		}
		// only bits 108..155 may change
		for i := 0; i < 264; i++ {
			if (i < 108 || i >= 156) && getBit(b, i) != getBit(orig, i) {
				t.Fatalf("%v: bit %d outside sync changed", s, i)
			}
		}
		// 4 errors tolerated, many more not
		for _, p := range []int{108, 120, 133, 155} {
			flipBit(b, p)
		}
		if got := DetectSync(b); got != s {
			t.Errorf("%v with 4 errors detected as %v", s, got)
		}
	}
	var z [BurstLen]byte
	if DetectSync(z[:]) != SyncNone {
		t.Error("zero burst has sync")
	}
	if DetectSync(IdleBurst[:]) != SyncBSData {
		t.Error("idle burst sync")
	}
	if !SyncBSVoice.IsVoice() || SyncBSVoice.IsData() || !SyncMSData.IsData() {
		t.Error("IsVoice/IsData")
	}
}

func TestSlotTypeErrorCorrection(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	pos := []int{98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 156, 157, 158, 159, 160, 161, 162, 163, 164}
	for n := 0; n < 2000; n++ {
		b := randBurst(r)
		cc, dt := uint8(r.Intn(16)), DataType(r.Intn(11))
		EncodeSlotType(b, cc, dt)
		for k := r.Intn(4); k > 0; k-- {
			flipBit(b, pos[r.Intn(len(pos))])
		}
		gcc, gdt, ok := DecodeSlotType(b)
		if !ok || gcc != cc || gdt != dt {
			t.Fatalf("slot type %d/%v -> %d/%v ok=%v", cc, dt, gcc, gdt, ok)
		}
	}
}

func TestEMBErrorCorrection(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	pos := []int{108, 109, 110, 111, 112, 113, 114, 115, 148, 149, 150, 151, 152, 153, 154}
	for n := 0; n < 2000; n++ {
		b := randBurst(r)
		e := EMB{CC: uint8(r.Intn(16)), PI: r.Intn(2) == 1, LCSS: uint8(r.Intn(4))}
		EncodeEMB(e, b)
		p1 := r.Intn(len(pos))
		flipBit(b, pos[p1])
		if r.Intn(2) == 1 {
			p2 := (p1 + 1 + r.Intn(len(pos)-1)) % len(pos)
			flipBit(b, pos[p2])
		}
		g, ok := DecodeEMB(b)
		if !ok || g != e {
			t.Fatalf("EMB %+v -> %+v ok=%v", e, g, ok)
		}
	}
}

func TestEmbeddedSignalling(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	b := randBurst(r)
	orig := append([]byte(nil), b...)
	f := [4]byte{0xDE, 0xAD, 0xBE, 0xEF}
	SetEmbedded(b, f)
	if GetEmbedded(b) != f {
		t.Fatal("embedded round trip")
	}
	for i := 0; i < 264; i++ {
		if (i < 116 || i >= 148) && getBit(b, i) != getBit(orig, i) {
			t.Fatalf("bit %d outside embedded field changed", i)
		}
	}
}

func TestBPTCRoundTripAndErrors(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for n := 0; n < 500; n++ {
		var p [12]byte
		r.Read(p[:])
		b := randBurst(r)
		orig := append([]byte(nil), b...)
		BPTCEncode(p, b)
		// sync and slot type bits untouched
		for i := 98; i < 166; i++ {
			if getBit(b, i) != getBit(orig, i) {
				t.Fatalf("bit %d of slot type/sync changed", i)
			}
		}
		got, ok := BPTCDecode(b)
		if !ok || got != p {
			t.Fatalf("round trip %x -> %x ok=%v", p, got, ok)
		}
		// up to 3 random errors in the info bits are corrected
		c := append([]byte(nil), b...)
		for k := 0; k < 3; k++ {
			flipBit(c, infoBitPos(r.Intn(196)))
		}
		got, ok = BPTCDecode(c)
		if !ok || got != p {
			t.Fatalf("3 errors: %x -> %x ok=%v", p, got, ok)
		}
	}
}

func TestFullLCRoundTripAndErrors(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	for n := 0; n < 300; n++ {
		lc := LC{PF: r.Intn(2) == 1, FLCO: FLCO(r.Intn(64)), FID: uint8(r.Intn(256)), Options: uint8(r.Intn(256)),
			Dst: uint32(r.Intn(1 << 24)), Src: uint32(r.Intn(1 << 24))}
		for _, dt := range []DataType{DTVoiceLCHeader, DTTerminatorLC} {
			b := randBurst(r)
			EncodeFullLC(lc, dt, b)
			flipBit(b, infoBitPos(r.Intn(196)))
			flipBit(b, infoBitPos(r.Intn(196)))
			g, ok := DecodeFullLC(b, dt)
			if !ok || g != lc {
				t.Fatalf("LC %+v -> %+v ok=%v", lc, g, ok)
			}
			if ParseLC(lc.Bytes()) != lc {
				t.Fatal("ParseLC/Bytes")
			}
		}
	}
	if _, ok := DecodeFullLC(make([]byte, BurstLen), DTCSBK); ok {
		t.Error("full LC with unsupported data type")
	}
	if !(LC{Options: 0x80}).Emergency() || (LC{Options: 0x40}).Emergency() {
		t.Error("Emergency")
	}
}

func TestEmbeddedLC(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	var d EmbeddedDecoder
	for n := 0; n < 300; n++ {
		var lc [9]byte
		r.Read(lc[:])
		frags := EncodeEmbeddedLC(lc)
		// a single bit error in the Hamming protected rows is corrected
		if r.Intn(2) == 1 {
			a := r.Intn(128)
			for embInterleave[a] >= 112 {
				a = r.Intn(128)
			}
			frags[a>>5][(a>>3)&3] ^= 0x80 >> uint(a&7)
		}
		for i := 0; i < 4; i++ {
			got, done := d.Add(EmbeddedLCSS(i), frags[i])
			if i < 3 && done {
				t.Fatal("complete early")
			}
			if i == 3 && (!done || got != lc) {
				t.Fatalf("embedded LC %x -> %x done=%v", lc, got, done)
			}
		}
	}
	// out of sequence fragments never complete
	frags := EncodeEmbeddedLC([9]byte{1, 2, 3})
	d.Reset()
	d.Add(LCSSFirst, frags[0])
	d.Add(LCSSCont, frags[1])
	if _, done := d.Add(LCSSLast, frags[3]); done {
		t.Error("completed with a missing fragment")
	}
	d.Add(LCSSFirst, frags[0])
	d.Reset()
	d.Add(LCSSCont, frags[1])
	d.Add(LCSSCont, frags[2])
	if _, done := d.Add(LCSSLast, frags[3]); done {
		t.Error("completed after Reset")
	}
}

// Embedded LC vectors (four fragments concatenated) from ok-dmrlib.
func TestEmbeddedLCExternalVectors(t *testing.T) {
	cases := []struct {
		hex      string
		flco     FLCO
		src, dst uint32
	}{
		{"0300030a0f0006060f033a030c393530", FLCOGroup, 2145007, 6},
		{"03000a03060906060f03030a05000c09", FLCOGroup, 2145007, 9},
		{"0a00030a170a06050c11220005223f3a", FLCOGroup, 2145016, 2149},
		{"09001d17271e81b730060c9a9a8e09b1", FLCOPrivate, 250997, 2504105},
	}
	for _, c := range cases {
		raw := mustHex(t, c.hex)
		var d EmbeddedDecoder
		var lc [9]byte
		var done bool
		for i := 0; i < 4; i++ {
			var f [4]byte
			copy(f[:], raw[i*4:])
			lc, done = d.Add(EmbeddedLCSS(i), f)
		}
		p := ParseLC(lc)
		if !done || p.FLCO != c.flco || p.Src != c.src || p.Dst != c.dst {
			t.Errorf("%s: %+v done=%v", c.hex, p, done)
		}
		frags := EncodeEmbeddedLC(lc)
		var all []byte
		for _, f := range frags {
			all = append(all, f[:]...)
		}
		if !bytes.Equal(all, raw) {
			t.Errorf("re-encode %x want %x", all, raw)
		}
	}

	// GPS info LC
	raw := mustHex(t, "2100122d8d1b3318305a5c2debb7c92d")
	var d EmbeddedDecoder
	var lc [9]byte
	var done bool
	for i := 0; i < 4; i++ {
		var f [4]byte
		copy(f[:], raw[i*4:])
		lc, done = d.Add(EmbeddedLCSS(i), f)
	}
	lat, lon, ok := ParseGPSInfoLC(lc)
	if !done || !ok || (lc[2]>>1)&7 != 7 {
		t.Errorf("GPS LC %x: %v %v ok=%v", lc, lat, lon, ok)
	}
}

func TestGPSInfoLC(t *testing.T) {
	for _, p := range [][2]float64{{50.1109, 8.6821}, {-33.8688, 151.2093}, {0, 0}, {89.9, -179.9}, {-12.5, -77.03}} {
		lc := GPSInfoLC(p[0], p[1], 2)
		lat, lon, ok := ParseGPSInfoLC(lc)
		if !ok || math.Abs(lat-p[0]) > 1e-4 || math.Abs(lon-p[1]) > 1e-4 {
			t.Errorf("GPS %v -> %v,%v ok=%v", p, lat, lon, ok)
		}
	}
	if _, _, ok := ParseGPSInfoLC(LC{Src: 1}.Bytes()); ok {
		t.Error("non GPS LC accepted")
	}
}

func TestTalkerAliasUTF16(t *testing.T) {
	// Header and blocks from ok-dmrlib (format 3, 13 characters).
	lcs := []string{"0400da00520034005748", "050000420050002000e0", "060044006d0069007408", "070000720069006900a8"}
	var ta TalkerAlias
	var s string
	var done bool
	for i, h := range lcs {
		var lc [9]byte
		copy(lc[:], mustHex(t, h))
		s, done = ta.Add(lc)
		if i < 3 && done {
			t.Fatal("complete early")
		}
	}
	if !done || s != "R4WBP Dmitrii" {
		t.Errorf("alias %q complete=%v", s, done)
	}
	// partial alias is returned while incomplete
	ta.Reset()
	var lc [9]byte
	copy(lc[:], mustHex(t, lcs[0]))
	if s, done = ta.Add(lc); done || s != "R4W" {
		t.Errorf("partial %q %v", s, done)
	}
}

func TestCSBKRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	for n := 0; n < 200; n++ {
		c := CSBK{LB: r.Intn(2) == 1, PF: r.Intn(2) == 1, Opcode: uint8(r.Intn(64)), FID: uint8(r.Intn(256))}
		r.Read(c.Data[:])
		b := randBurst(r)
		EncodeCSBK(c, b)
		flipBit(b, infoBitPos(r.Intn(196)))
		g, ok := DecodeCSBK(b)
		if !ok || g != c {
			t.Fatalf("CSBK %+v -> %+v ok=%v", c, g, ok)
		}
		// a data header mask must not validate as CSBK
		if _, ok := DecodeDataHeader(b); ok {
			t.Fatal("CSBK accepted as data header")
		}
	}
}

func TestDataHeaderRoundTrip(t *testing.T) {
	hs := []DataHeader{
		{DPF: DPFUnconfirmed, Group: true, SAP: 4, PadOctets: 17, Dst: 91, Src: 2620001, FullMessage: true, BlocksToFollow: 12, FSN: 7},
		{DPF: DPFConfirmed, ResponseRequested: true, HeaderCompression: true, SAP: 4, PadOctets: 3, Dst: 1, Src: 2,
			BlocksToFollow: 127, ReSync: true, SendSeq: 5, FSN: 15},
		{DPF: DPFResponse, SAP: 4, Dst: 3, Src: 4, BlocksToFollow: 0, Class: 2, Type: 3, Status: 4},
		{DPF: DPFDefinedShort, Group: true, SAP: 10, Dst: 5, Src: 6, BlocksToFollow: 45, ReSync: true, FullMessage: true, PadOctets: 9},
		{DPF: DPFRawShort, SAP: 10, Dst: 5, Src: 6, BlocksToFollow: 3, FullMessage: true},
		{DPF: DPFUDT, SAP: 0, Dst: 7, Src: 8, PadOctets: 5, BlocksToFollow: 4},
		{DPF: DPFProprietary, SAP: 9},
	}
	for _, h := range hs {
		b := make([]byte, BurstLen)
		EncodeDataHeader(h, b)
		g, ok := DecodeDataHeader(b)
		if !ok {
			t.Fatalf("%+v: decode failed", h)
		}
		g.Raw = [12]byte{}
		if g != h {
			t.Errorf("data header\n in  %+v\n out %+v", h, g)
		}
	}
	// fields not modelled survive via Raw
	h := DataHeader{DPF: DPFDefinedShort, Raw: [12]byte{8: 0xFC}}
	b := make([]byte, BurstLen)
	EncodeDataHeader(h, b)
	g, _ := DecodeDataHeader(b)
	if g.Raw[8]&0xFC != 0xFC {
		t.Errorf("DD format lost: %x", g.Raw[8])
	}
}

func TestRateDataRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	for n := 0; n < 200; n++ {
		b := randBurst(r)
		mid := append([]byte(nil), b...)

		var p12 [12]byte
		r.Read(p12[:])
		EncodeRate12(p12, b)
		if g, ok := DecodeRate12(b); !ok || g != p12 {
			t.Fatal("rate 1/2")
		}

		var p34 [18]byte
		r.Read(p34[:])
		EncodeRate34(p34, b)
		if g, ok := DecodeRate34(b); !ok || g != p34 {
			t.Fatal("rate 3/4")
		}
		flipBit(b, infoBitPos(r.Intn(196)))
		if g, ok := DecodeRate34(b); !ok || g != p34 {
			t.Fatalf("rate 3/4 with one error: %x ok=%v", g, ok)
		}

		var p1 [24]byte
		r.Read(p1[:])
		EncodeRate1(p1, b)
		if g, ok := DecodeRate1(b); !ok || g != p1 {
			t.Fatal("rate 1")
		}
		for i := 98; i < 166; i++ {
			if getBit(b, i) != getBit(mid, i) {
				t.Fatalf("bit %d of slot type/sync changed", i)
			}
		}
	}
}

func TestAMBE(t *testing.T) {
	r := rand.New(rand.NewSource(10))
	for n := 0; n < 100; n++ {
		b := randBurst(r)
		orig := append([]byte(nil), b...)
		var f [3][9]byte
		for i := range f {
			r.Read(f[i][:])
		}
		InsertAMBE(b, f)
		if ExtractAMBE(b) != f {
			t.Fatal("AMBE round trip")
		}
		for i := 108; i < 156; i++ {
			if getBit(b, i) != getBit(orig, i) {
				t.Fatalf("bit %d of sync/EMB changed", i)
			}
		}
	}
	if AMBEErrors(SilenceAMBE) != 0 {
		t.Error("silence frame has errors")
	}
	// single A or B bit errors are counted
	for _, p := range append(append([]uint8{}, ambeAPos[:3]...), ambeBPos[:3]...) {
		f := SilenceAMBE
		flipBit(f[:], int(p))
		if e := AMBEErrors(f); e != 1 {
			t.Errorf("bit %d: %d errors", p, e)
		}
		if g, _ := RegenerateAMBE(f); g != SilenceAMBE {
			t.Errorf("bit %d not repaired", p)
		}
	}
	// C bits are unprotected
	f := SilenceAMBE
	flipBit(f[:], int(ambeCPos[0]))
	if AMBEErrors(f) != 0 {
		t.Error("C bit counted")
	}
}

func TestCRC(t *testing.T) {
	// CRC-32 vectors from ok-dmrlib (CRC octets as transmitted).
	c32 := []struct{ data, crc string }{
		{"d6790062620003bf000700000000000000000000", "210b9a3d"},
		{"45000038fb410000401125490c23380b0d0008fd0fa10fa10024276a0d1a22047fffffff694728710f0a522c2d82534e6c0048564770402b", "82616528"},
		{"0600fb4f3d3f82afc6d80b42ce88668afc7d8b1807e83c308d95bb8be5dd59e95b2837e795af87005ae2a743535ca421601d", "c76ae25c"},
	}
	for _, c := range c32 {
		var got [4]byte
		binary.LittleEndian.PutUint32(got[:], CRC32Data(mustHex(t, c.data)))
		if hex.EncodeToString(got[:]) != c.crc {
			t.Errorf("CRC32 %x want %s", got, c.crc)
		}
	}
	// CRC-9 vectors from ok-dmrlib (rate 3/4 confirmed blocks, masked).
	c9 := []struct {
		data   string
		serial uint8
		want   uint16
		crc32  string
	}{
		{"47004d00500054002e004a0047004100", 17, 459, ""},
		{"2e00570047005400500044002e004a00", 16, 138, ""},
		{"4100470054002e00410047002e005400", 2, 2, ""},
		{"0100000101004d004d00470054002e00", 0, 409, ""},
		{"0001410048004f004a000000", 0, 447, "a197ccb4"},
		{"000000000000000000000000", 2, 312, "f486aed8"},
	}
	for _, c := range c9 {
		d := append(mustHex(t, c.data), mustHex(t, c.crc32)...)
		if got := CRC9(d, c.serial) ^ MaskRate34DataCRC9; got != c.want {
			t.Errorf("CRC9 %s/%d = %d want %d", c.data, c.serial, got, c.want)
		}
	}
	// CRC-CCITT check value of the DMR variant: ~CRC-16/XMODEM("123456789")
	if got := CRC16CCITT([]byte("123456789")); got != ^uint16(0x31C3) {
		t.Errorf("CRC16 %04x", got)
	}
}

func TestVoiceTx(t *testing.T) {
	lc := LC{FLCO: FLCOGroup, Dst: 91, Src: 2620001}
	for _, ms := range []bool{false, true} {
		v := NewVoiceTx(lc, 7, ms)
		if v.LC() != lc {
			t.Fatal("LC")
		}
		hdr := v.Header()
		if len(hdr) != DefaultVoiceHeaders {
			t.Fatalf("%d headers", len(hdr))
		}
		for _, h := range hdr {
			if len(h) != BurstLen || DetectSync(h) != DataSync(ms) {
				t.Fatal("header sync")
			}
			cc, dt, ok := DecodeSlotType(h)
			if !ok || cc != 7 || dt != DTVoiceLCHeader {
				t.Fatalf("header slot type %d %v", cc, dt)
			}
			if g, ok := DecodeFullLC(h, DTVoiceLCHeader); !ok || g != lc {
				t.Fatal("header LC")
			}
		}
		hdr[0][0] ^= 0xFF
		if bytes.Equal(hdr[0], hdr[1]) {
			t.Fatal("header bursts share memory")
		}

		var dec EmbeddedDecoder
		ambe := [3][9]byte{SilenceAMBE, SilenceAMBE, SilenceAMBE}
		for n := 0; n < 18; n++ {
			b := v.Next(ambe)
			seq := v.Seq()
			if int(seq) != n%6 {
				t.Fatalf("seq %d at %d", seq, n)
			}
			if ExtractAMBE(b) != ambe {
				t.Fatal("voice payload")
			}
			if seq == 0 {
				if DetectSync(b) != VoiceSync(ms) {
					t.Fatal("burst A sync")
				}
				continue
			}
			if DetectSync(b) != SyncNone {
				t.Fatal("sync in burst B-F")
			}
			e, ok := DecodeEMB(b)
			if !ok || e.CC != 7 || e.PI {
				t.Fatalf("EMB %+v", e)
			}
			if seq == 5 {
				if e.LCSS != LCSSSingle || GetEmbedded(b) != [4]byte{} {
					t.Fatal("burst F must carry a null embedded fragment")
				}
				continue
			}
			if e.LCSS != EmbeddedLCSS(int(seq-1)) {
				t.Fatalf("LCSS %d in burst %d", e.LCSS, seq)
			}
			got, done := dec.Add(e.LCSS, GetEmbedded(b))
			if seq == 4 && (!done || ParseLC(got) != lc) {
				t.Fatalf("embedded LC %x done=%v", got, done)
			}
		}

		// switching the embedded LC applies at the next superframe
		alias := EncodeTalkerAlias("DL1ABC")[0]
		v.SetEmbeddedLC(alias)
		for n := 0; n < 6; n++ {
			b := v.Next(ambe)
			if e, _ := DecodeEMB(b); v.Seq() >= 1 && v.Seq() <= 4 {
				if got, done := dec.Add(e.LCSS, GetEmbedded(b)); done && got != alias {
					t.Fatal("embedded alias")
				}
			}
		}

		term := v.Terminator()
		if DetectSync(term) != DataSync(ms) {
			t.Fatal("terminator sync")
		}
		if _, dt, ok := DecodeSlotType(term); !ok || dt != DTTerminatorLC {
			t.Fatal("terminator slot type")
		}
		if g, ok := DecodeFullLC(term, DTTerminatorLC); !ok || g != lc {
			t.Fatal("terminator LC")
		}
	}
}

// Decoders must never panic, whatever the input.
func TestGarbageInput(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	inputs := [][]byte{nil, {}, make([]byte, 5), make([]byte, 32)}
	for i := 0; i < 3000; i++ {
		inputs = append(inputs, randBurst(r))
	}
	var ta TalkerAlias
	var ed EmbeddedDecoder
	for _, b := range inputs {
		DetectSync(b)
		SetSync(append([]byte(nil), b...), SyncBSData)
		DecodeSlotType(b)
		DecodeEMB(b)
		GetEmbedded(b)
		BPTCDecode(b)
		DecodeFullLC(b, DTVoiceLCHeader)
		DecodeFullLCRaw(b, DTTerminatorLC)
		DecodeCSBK(b)
		DecodeDataHeader(b)
		DecodeRate12(b)
		DecodeRate34(b)
		DecodeRate1(b)
		f := ExtractAMBE(b)
		for _, x := range f {
			AMBEErrors(x)
			RegenerateAMBE(x)
		}
		InsertAMBE(append([]byte(nil), b...), f)
		var lc [9]byte
		var frag [4]byte
		copy(lc[:], b)
		copy(frag[:], b)
		lc[0] = 4 + byte(r.Intn(4))
		ta.Add(lc)
		ParseGPSInfoLC(lc)
		ed.Add(uint8(r.Intn(4)), frag)
		CRC32Data(b)
		CRC9(b, uint8(r.Intn(128)))
		CRC16CCITT(b)
	}
	// short buffers are rejected, not written
	short := make([]byte, 10)
	EncodeSlotType(short, 1, DTCSBK)
	EncodeEMB(EMB{CC: 1}, short)
	SetEmbedded(short, [4]byte{1})
	BPTCEncode([12]byte{1}, short)
	EncodeRate34([18]byte{1}, short)
	EncodeRate1([24]byte{1}, short)
	EncodeCSBK(CSBK{}, short)
	if !bytes.Equal(short, make([]byte, 10)) {
		t.Error("short buffer modified")
	}
	if _, ok := BPTCDecode(short); ok {
		t.Error("short buffer decoded")
	}
}

func BenchmarkExtractAMBE(b *testing.B) {
	s := SilenceBurst
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ExtractAMBE(s[:])
	}
}

func BenchmarkInsertAMBE(b *testing.B) {
	s := SilenceBurst
	f := ExtractAMBE(s[:])
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		InsertAMBE(s[:], f)
	}
}

func BenchmarkDecodeEMB(b *testing.B) {
	s := make([]byte, BurstLen)
	EncodeEMB(EMB{CC: 1, LCSS: 3}, s)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DecodeEMB(s)
	}
}

func BenchmarkAMBEErrors(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = AMBEErrors(SilenceAMBE)
	}
}

func BenchmarkBPTCDecode(b *testing.B) {
	s := make([]byte, BurstLen)
	BPTCEncode([12]byte{1, 2, 3}, s)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = BPTCDecode(s)
	}
}

func BenchmarkVoiceTxNext(b *testing.B) {
	v := NewVoiceTx(LC{Dst: 91, Src: 2620001}, 1, false)
	f := [3][9]byte{SilenceAMBE, SilenceAMBE, SilenceAMBE}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = v.Next(f)
	}
}
