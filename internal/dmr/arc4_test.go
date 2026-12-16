package dmr

import (
	"encoding/hex"
	"math/rand"
	"testing"
)

func TestRC4Vector(t *testing.T) {
	// Standard test vector: key "Key".
	if got := hex.EncodeToString(rc4Stream([]byte("Key"), 0, 9)); got != "eb9f7781b734ca72a7" {
		t.Fatalf("rc4 keystream %s", got)
	}
}

// The PI header encoder reproduces a header received from a radio
// (ARC4, key ID 3, MI 7309B2FC, group 23425) bit for bit, CRC included.
func TestPIHeaderMatchesRadio(t *testing.T) {
	b := make([]byte, BurstLen)
	EncodeBPTCCRC(EncodePIHeader(AlgARC4, 3, 0x7309b2fc, 23425), MaskPIHeader, b)
	p, ok := DecodeBPTCCRC(b, MaskPIHeader)
	if !ok || hex.EncodeToString(p[:]) != "2110037309b2fc005b81a67a" {
		t.Fatalf("PI header %x ok=%v", p, ok)
	}
}

func TestEnhancedPrivacyRoundTrip(t *testing.T) {
	key := [5]byte{0x12, 0x34, 0x56, 0x78, 0x9A}
	rng := rand.New(rand.NewSource(3))
	ks := EPKeystream(key, 0x7309b2fc)
	for i := 0; i < 200; i++ {
		var f [9]byte
		rng.Read(f[:])
		f, _ = RegenerateAMBE(f)
		if AMBEErrors(f) != 0 {
			continue
		}
		k := ks[i%18]
		enc := EPApply(f, k)
		if enc == f || AMBEErrors(enc) != 0 || EPApply(enc, k) != f {
			t.Fatal("ARC4 frame round trip")
		}
	}
	if EPNextMI(0x7309b2fc) == 0x7309b2fc || EPNextMI(0) != 0 {
		t.Fatal("MI LFSR")
	}
}

// A VoiceTx with Enhanced Privacy encrypts per superframe with the MI of
// the PI header, advancing it after burst F.
func TestVoiceTxEnhancedPrivacy(t *testing.T) {
	key := [5]byte{1, 2, 3, 4, 5}
	v := NewVoiceTx(LC{FLCO: FLCOGroup, Src: 1, Dst: 23425}, 1, true)
	v.SetEnhancedPrivacy(3, key, 0xCAFEBABE)
	p, ok := DecodeBPTCCRC(v.PIHeader(), MaskPIHeader)
	if !ok || p[0] != AlgARC4 || p[2] != 3 {
		t.Fatalf("PI %x", p)
	}
	mi := uint32(0xCAFEBABE)
	for sf := 0; sf < 3; sf++ {
		ks := EPKeystream(key, mi)
		for n := 0; n < 6; n++ {
			b := v.Next([3][9]byte{SilenceAMBE, SilenceAMBE, SilenceAMBE})
			got := ExtractAMBE(b)
			for i := 0; i < 3; i++ {
				if EPApply(got[i], ks[n*3+i]) != SilenceAMBE {
					t.Fatalf("superframe %d burst %d frame %d not decryptable", sf, n, i)
				}
			}
		}
		mi = EPNextMI(mi)
	}
}
