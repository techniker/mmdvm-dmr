package pocsag

import (
	"encoding/binary"
	"testing"
)

// The standard idle and sync codewords are valid BCH(31,21) codewords.
func TestReferenceCodewords(t *testing.T) {
	if codeword(IdleWord>>11) != IdleWord || !Valid(SyncWord) {
		t.Fatalf("idle %08X sync valid %v", codeword(IdleWord>>11), Valid(SyncWord))
	}
}

func words(b [][BatchBytes]byte) []uint32 {
	var out []uint32
	for _, x := range b {
		for i := 0; i < 17; i++ {
			out = append(out, binary.BigEndian.Uint32(x[i*4:]))
		}
	}
	return out
}

// decodeAlpha reads back an alphanumeric message from message codewords.
func decodeAlpha(ws []uint32) string {
	var bits []byte
	for _, w := range ws {
		d := w >> 11 & 0xFFFFF
		for j := 19; j >= 0; j-- {
			bits = append(bits, byte(d>>uint(j))&1)
		}
	}
	var s []byte
	for i := 0; i+7 <= len(bits); i += 7 {
		var c byte
		for k := 0; k < 7; k++ {
			c |= bits[i+k] << uint(k)
		}
		if c != 0 {
			s = append(s, c)
		}
	}
	return string(s)
}

func TestEncodeAlphaPage(t *testing.T) {
	b, err := Encode([]Page{{RIC: 1234567, Function: 3, Kind: Alpha, Text: "Einsatz Halle 2"}})
	if err != nil {
		t.Fatal(err)
	}
	ws := words(b)
	frame := 1234567 & 7
	addr := ws[1+frame*2]
	if !Valid(addr) || addr>>31 != 0 || addr>>13&0x3FFFF != 1234567>>3 || addr>>11&3 != 3 {
		t.Fatalf("address codeword %08X", addr)
	}
	var msg []uint32
	for _, w := range ws[2+frame*2:] {
		if w == SyncWord {
			continue
		}
		if w>>31 == 0 {
			break // idle or next address
		}
		if !Valid(w) {
			t.Fatalf("invalid message codeword %08X", w)
		}
		msg = append(msg, w)
	}
	if got := decodeAlpha(msg); got != "Einsatz Halle 2" {
		t.Fatalf("message %q", got)
	}
	for i, w := range ws {
		if i%17 == 0 && w != SyncWord {
			t.Fatalf("batch %d without sync", i/17)
		}
	}
}

func TestEncodeNumericAndErrors(t *testing.T) {
	b, err := Encode([]Page{{RIC: 8, Kind: Numeric, Text: "112"}, {RIC: 9, Kind: Tone, Function: 1}})
	if err != nil || len(b) == 0 {
		t.Fatal(err)
	}
	ws := words(b)
	// RIC 8 -> frame 0; first message codeword: digits 1,1,2 bit-reversed, padded with spaces.
	if ws[1]>>13&0x3FFFF != 1 || ws[2]>>11&0xFFFFF != 0x88433 {
		t.Fatalf("numeric codewords %08X %08X (data %05X)", ws[1], ws[2], ws[2]>>11&0xFFFFF)
	}
	if _, err := Encode([]Page{{RIC: 1, Kind: Numeric, Text: "12a"}}); err == nil {
		t.Fatal("letters accepted in a numeric page")
	}
	if _, err := Encode([]Page{{RIC: 1 << 21, Kind: Tone}}); err == nil {
		t.Fatal("RIC out of range accepted")
	}
}
