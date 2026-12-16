package dmr

import (
	"math/rand"
	"testing"
)

// Rate 3/4 blocks must survive scattered bit errors as seen on weak signals.
func TestRate34CorrectsBitErrors(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, nerr := range []int{1, 2, 4} {
		okCount := 0
		const trials = 300
		for n := 0; n < trials; n++ {
			var p [18]byte
			rng.Read(p[:])
			b := make([]byte, BurstLen)
			EncodeRate34(p, b)
			for _, i := range rng.Perm(196)[:nerr] {
				pos := infoBitPos(i)
				setBit(b, pos, getBit(b, pos)^1)
			}
			got, ok := DecodeRate34(b)
			if ok && got == p {
				okCount++
			}
		}
		t.Logf("%2d bit errors: %d/%d blocks recovered", nerr, okCount, trials)
		// The code's free distance is small: two errors in neighbouring symbols
		// can be uncorrectable. The previous decoder managed 264 and 117.
		min := map[int]int{1: trials, 2: 275, 4: 170}[nerr]
		if okCount < min {
			t.Errorf("%d bit errors: only %d/%d recovered (want ≥ %d)", nerr, okCount, trials, min)
		}
	}
}
