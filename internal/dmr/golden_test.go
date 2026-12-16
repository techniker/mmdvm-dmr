package dmr

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"testing"
)

func gold(t *testing.T, key string) []byte {
	t.Helper()
	s, ok := golden[key]
	if !ok {
		t.Fatalf("missing golden vector %q", key)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("golden %q: %v", key, err)
	}
	return b
}

func goldInt(t *testing.T, key string) int {
	t.Helper()
	v, err := strconv.Atoi(golden[key])
	if err != nil {
		t.Fatalf("golden %q: %v", key, err)
	}
	return v
}

func checkHex(t *testing.T, key string, got []byte) {
	t.Helper()
	if want := golden[key]; hex.EncodeToString(got) != want {
		t.Errorf("%s:\n got  %x\n want %s", key, got, want)
	}
}

type fnv64 uint64

func newFNV() fnv64          { return 1469598103934665603 }
func (h *fnv64) byte(b byte) { *h ^= fnv64(b); *h *= 1099511628211 }
func (h *fnv64) u32(v uint32) {
	h.byte(byte(v))
	h.byte(byte(v >> 8))
	h.byte(byte(v >> 16))
	h.byte(byte(v >> 24))
}
func (h fnv64) String() string { return fmt.Sprintf("%016x", uint64(h)) }

func checkHash(t *testing.T, key string, h fnv64) {
	t.Helper()
	if h.String() != golden[key] {
		t.Errorf("%s: got %s want %s", key, h, golden[key])
	}
}

// Exhaustive comparison of the block code encoders and decoders.
func TestGoldenCodeTables(t *testing.T) {
	h := newFNV()
	for v := 0; v < 256; v++ {
		for _, b := range golay2087Encode(uint8(v)) {
			h.byte(b)
		}
	}
	checkHash(t, "hash_golay2087_enc", h)

	h = newFNV()
	for c := uint32(0); c < 1<<19; c++ {
		v, _ := golay2087Decode([3]byte{byte(c >> 11), byte(c >> 3), byte(c&7) << 5})
		h.byte(v)
	}
	checkHash(t, "hash_golay2087_dec", h)

	h = newFNV()
	for v := 0; v < 128; v++ {
		w := qr1676Enc[v]
		h.byte(byte(w >> 8))
		h.byte(byte(w))
	}
	checkHash(t, "hash_qr1676_enc", h)

	h = newFNV()
	for c := uint32(0); c < 1<<15; c++ {
		v, _ := qr1676Decode(uint16(c << 1))
		h.byte(v)
	}
	checkHash(t, "hash_qr1676_dec", h)

	h = newFNV()
	for d := 0; d < 4096; d++ {
		h.u32(golay23127Enc[d])
	}
	checkHash(t, "hash_golay23127_enc", h)
	h = newFNV()
	for d := 0; d < 4096; d++ {
		h.u32(golay24128Enc[d])
	}
	checkHash(t, "hash_golay24128_enc", h)

	if testing.Short() {
		t.Skip("skipping exhaustive Golay decoder comparison in short mode")
	}
	h = newFNV()
	for c := uint32(0); c < 1<<23; c++ {
		v, _ := golay23127DecodeWord(c)
		h.u32(v)
	}
	checkHash(t, "hash_golay23127_dec", h)
	h = newFNV()
	for c := uint32(0); c < 1<<24; c++ {
		v, ok := golay24128DecodeWord(c)
		h.u32(v)
		if ok {
			h.byte(1)
		} else {
			h.byte(0)
		}
	}
	checkHash(t, "hash_golay24128_dec", h)
}

func TestGoldenSlotType(t *testing.T) {
	h := newFNV()
	for cc := uint8(0); cc < 16; cc++ {
		for dt := DataType(0); dt < 16; dt++ {
			b := make([]byte, BurstLen)
			EncodeSlotType(b, cc, dt)
			for _, x := range b {
				h.byte(x)
			}
			if cc == 1 && (dt == 1 || dt == 2 || dt == 3 || dt == 6 || dt == 9) {
				checkHex(t, fmt.Sprintf("slottype_cc1_dt%d", dt), b)
			}
			gcc, gdt, ok := DecodeSlotType(b)
			if !ok || gcc != cc || gdt != dt {
				t.Errorf("slot type %d/%d decoded as %d/%d ok=%v", cc, dt, gcc, gdt, ok)
			}
		}
	}
	checkHash(t, "hash_slottype", h)
}

func TestGoldenEMB(t *testing.T) {
	var all []byte
	for cc := uint8(0); cc < 16; cc++ {
		for pi := 0; pi < 2; pi++ {
			for l := uint8(0); l < 4; l++ {
				b := make([]byte, BurstLen)
				e := EMB{CC: cc, PI: pi == 1, LCSS: l}
				EncodeEMB(e, b)
				all = append(all, b[13], b[14], b[18], b[19])
				got, ok := DecodeEMB(b)
				if !ok || got != e {
					t.Errorf("EMB %+v decoded as %+v ok=%v", e, got, ok)
				}
			}
		}
	}
	checkHex(t, "emb_all", all)
}

var bptcPayloads = [3][12]byte{
	{},
	{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x10, 0x32, 0x54, 0x76},
	{0xff, 0xfe, 0xfd, 0xfc, 0x80, 0x40, 0x20, 0x10, 0x08, 0x04, 0x02, 0x01},
}

func flipBit(b []byte, i int) { b[i>>3] ^= 0x80 >> uint(i&7) }

func TestGoldenBPTC(t *testing.T) {
	for i, p := range bptcPayloads {
		b := make([]byte, BurstLen)
		for j := range b {
			b[j] = 0xA5
		}
		BPTCEncode(p, b)
		checkHex(t, fmt.Sprintf("bptc_enc_%d", i), b)
		flipBit(b, 5)
		flipBit(b, 70)
		flipBit(b, 200)
		got, ok := BPTCDecode(b)
		checkHex(t, fmt.Sprintf("bptc_dec_err_%d", i), got[:])
		if !ok || got != p {
			t.Errorf("BPTC %d: corrected payload %x ok=%v", i, got, ok)
		}
	}
	idle := IdleBurst
	got, ok := BPTCDecode(idle[:])
	if !ok {
		t.Error("idle burst BPTC not clean")
	}
	checkHex(t, "idle_payload", got[:])
}

var goldenLCs = []LC{
	{FLCO: FLCOGroup, Src: 2620001, Dst: 91},
	{FLCO: FLCOPrivate, FID: 0x10, Options: 0x20, Src: 1234567, Dst: 7654321},
	{FLCO: FLCOGroup, Options: 0x80, Src: 16777215, Dst: 1},
}

func TestGoldenFullLC(t *testing.T) {
	for i, lc := range goldenLCs {
		par := RS129Encode(lc.Bytes())
		checkHex(t, fmt.Sprintf("rs129_%d", i), par[:])
		for _, dt := range []DataType{DTVoiceLCHeader, DTTerminatorLC} {
			b := make([]byte, BurstLen)
			SetSync(b, SyncBSData)
			EncodeFullLC(lc, dt, b)
			EncodeSlotType(b, 1, dt)
			checkHex(t, fmt.Sprintf("fulllc_%d_dt%d", i, dt), b)

			g, ok := DecodeFullLC(gold(t, fmt.Sprintf("fulllc_%d_dt%d", i, dt)), dt)
			if !ok || g != lc {
				t.Errorf("full LC %d dt %d: decoded %+v ok=%v", i, dt, g, ok)
			}
			// wrong mask must fail
			other := DTTerminatorLC
			if dt == DTTerminatorLC {
				other = DTVoiceLCHeader
			}
			if _, ok := DecodeFullLC(b, other); ok {
				t.Errorf("full LC %d decoded with wrong data type", i)
			}
		}
		frags := EncodeEmbeddedLC(lc.Bytes())
		var all []byte
		for _, f := range frags {
			all = append(all, f[:]...)
		}
		checkHex(t, fmt.Sprintf("embedded_%d", i), all)
		checkHex(t, fmt.Sprintf("embedded_lcss_%d", i),
			[]byte{EmbeddedLCSS(0), EmbeddedLCSS(1), EmbeddedLCSS(2), EmbeddedLCSS(3)})
	}
}

func TestGoldenCSBK(t *testing.T) {
	in := [2][10]byte{
		{0xBD, 0x00, 0x80, 0x0A, 0x00, 0x00, 0x5B, 0x27, 0xFA, 0x61},
		{0x38, 0x00, 0x00, 0x00, 0x27, 0xFA, 0x61, 0x27, 0xFA, 0x62},
	}
	for i, d := range in {
		c := ParseCSBK(d)
		b := make([]byte, BurstLen)
		EncodeCSBK(c, b)
		checkHex(t, fmt.Sprintf("csbk_%d", i), b)
		g, ok := DecodeCSBK(gold(t, fmt.Sprintf("csbk_%d", i)))
		if !ok || g != c {
			t.Errorf("CSBK %d: decoded %+v ok=%v", i, g, ok)
		}
	}
	c, _ := DecodeCSBK(gold(t, "csbk_0"))
	if !c.LB || c.Opcode != CSBKOPreamble || c.Dst() != 91 || c.Src() != 2620001 {
		t.Errorf("preamble CSBK fields: %+v dst %d src %d", c, c.Dst(), c.Src())
	}
}

func TestGoldenDataHeader(t *testing.T) {
	in := [3][10]byte{
		{0x82, 0x40, 0x00, 0x00, 0x5B, 0x27, 0xFA, 0x61, 0x83, 0x00},
		{0x43, 0x48, 0x27, 0xFA, 0x62, 0x27, 0xFA, 0x61, 0x85, 0x92},
		{0x01, 0x40, 0x27, 0xFA, 0x61, 0x27, 0xFA, 0x62, 0x00, 0x08},
	}
	for i, d := range in {
		crc := CRC16CCITT(d[:])
		checkHex(t, fmt.Sprintf("crc16_%d", i), []byte{byte(crc >> 8), byte(crc)})

		h, ok := DecodeDataHeader(gold(t, fmt.Sprintf("dataheader_%d", i)))
		if !ok {
			t.Fatalf("data header %d: decode failed", i)
		}
		if h.Bytes() != d {
			t.Errorf("data header %d: Bytes %x want %x", i, h.Bytes(), d)
		}
		// rebuild from fields only
		h.Raw = [12]byte{}
		b := make([]byte, BurstLen)
		EncodeDataHeader(h, b)
		checkHex(t, fmt.Sprintf("dataheader_%d", i), b)
	}
	h, _ := DecodeDataHeader(gold(t, "dataheader_0"))
	if h.DPF != DPFUnconfirmed || !h.Group || h.SAP != 4 || h.Dst != 91 || h.Src != 2620001 ||
		!h.FullMessage || h.BlocksToFollow != 3 {
		t.Errorf("unconfirmed header fields: %+v", h)
	}
	h, _ = DecodeDataHeader(gold(t, "dataheader_1"))
	if h.DPF != DPFConfirmed || h.Group || !h.ResponseRequested || h.PadOctets != 8 ||
		h.BlocksToFollow != 5 || !h.ReSync || h.SendSeq != 1 || h.FSN != 2 {
		t.Errorf("confirmed header fields: %+v", h)
	}
	h, _ = DecodeDataHeader(gold(t, "dataheader_2"))
	if h.DPF != DPFResponse || h.Class != 0 || h.Type != 1 || h.Status != 0 {
		t.Errorf("response header fields: %+v", h)
	}
}

func TestGoldenTrellis(t *testing.T) {
	var p [2][18]byte
	for i := 0; i < 18; i++ {
		p[0][i] = byte(i*17 + 3)
		p[1][i] = byte(0xFF - i)
	}
	for i := range p {
		b := make([]byte, BurstLen)
		EncodeRate34(p[i], b)
		checkHex(t, fmt.Sprintf("trellis_enc_%d", i), b)
		flipBit(b, 10)
		flipBit(b, 180)
		got, ok := DecodeRate34(b)
		checkHex(t, fmt.Sprintf("trellis_dec_%d", i), got[:])
		if ok != (golden[fmt.Sprintf("trellis_ok_%d", i)] == "1") || got != p[i] {
			t.Errorf("trellis %d: %x ok=%v", i, got, ok)
		}
	}
}

func TestGoldenAMBE(t *testing.T) {
	sb := SilenceBurst
	total := 0
	for _, f := range ExtractAMBE(sb[:]) {
		if f != SilenceAMBE {
			t.Errorf("silence burst frame %x", f)
		}
		total += AMBEErrors(f)
	}
	if want := goldInt(t, "ambe_silence_errors"); total != want || total != 0 {
		t.Errorf("silence errors %d want %d", total, want)
	}
	for i := 0; i < 40; i++ {
		in := gold(t, fmt.Sprintf("ambe_in_%d", i))
		var sum int
		var regen [3][9]byte
		for k, f := range ExtractAMBE(in) {
			e := AMBEErrors(f)
			r, e2 := RegenerateAMBE(f)
			if e != e2 {
				t.Errorf("vector %d frame %d: AMBEErrors %d, RegenerateAMBE %d", i, k, e, e2)
			}
			regen[k] = r
			sum += e
		}
		if want := goldInt(t, fmt.Sprintf("ambe_err_%d", i)); sum != want {
			t.Errorf("vector %d: errors %d want %d", i, sum, want)
		}
		out := append([]byte(nil), in...)
		InsertAMBE(out, regen)
		checkHex(t, fmt.Sprintf("ambe_out_%d", i), out)
	}
}

func TestGoldenTalkerAlias(t *testing.T) {
	texts := []string{"DL1ABC Test", "Björn Heller", "ABCDEFGHIJKLMNOPQRSTUVWXYZ01234"}
	for i, s := range texts {
		lcs := EncodeTalkerAlias(s)
		var all []byte
		for _, lc := range lcs {
			all = append(all, lc[2:]...)
		}
		checkHex(t, fmt.Sprintf("ta_%d", i), all)

		var ta TalkerAlias
		var got string
		var done bool
		for j := len(lcs) - 1; j >= 0; j-- { // out of order on purpose
			got, done = ta.Add(lcs[j])
		}
		if !done || got != s {
			t.Errorf("talker alias %q decoded as %q complete=%v", s, got, done)
		}
	}
}
