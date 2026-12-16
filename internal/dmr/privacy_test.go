package dmr

import (
	"math/rand"
	"testing"
)

func TestBasicPrivacyRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 500; i++ {
		// A valid frame: random information bits, proper FEC.
		var f [9]byte
		rng.Read(f[:])
		f, _ = RegenerateAMBE(f)
		if AMBEErrors(f) != 0 {
			continue // muted replacement frame: not a consistent codeword pair
		}
		key := uint8(1 + rng.Intn(255))
		enc := BasicPrivacyAMBE(f, key)
		if AMBEErrors(enc) != 0 {
			t.Fatal("encrypted frame has broken FEC")
		}
		if enc == f {
			t.Fatal("key did not change the frame")
		}
		if back := BasicPrivacyAMBE(enc, key); back != f {
			t.Fatalf("key %d: round trip failed", key)
		}
	}
	if BPKey(132) != 0x688A || BPKey(136) != 0x078C || BPKey(255) != 0x98F6 || BPKey(0) != 0 {
		t.Fatal("key table")
	}
}

// Only the 48 keystream bits change; the 49th information bit (the last C
// bit) is never touched.
func TestBasicPrivacyKeepsLastBit(t *testing.T) {
	f := SilenceAMBE
	for key := 1; key < 256; key++ {
		enc := BasicPrivacyAMBE(f, uint8(key))
		if getBit(enc[:], int(ambeCPos[24])) != getBit(f[:], int(ambeCPos[24])) {
			t.Fatalf("key %d changed the last information bit", key)
		}
	}
}
