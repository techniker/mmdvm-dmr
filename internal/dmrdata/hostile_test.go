package dmrdata

import (
	"math"
	"testing"
)

// Lengths beyond 31 bits must not turn negative where int has 32 bits, as on
// the Pi. Run with GOARCH=386 to cover that.
func TestLRRPHugeLengths(t *testing.T) {
	for _, b := range [][]byte{
		{0x0D, 0x8F, 0xFF, 0xFF, 0xFF, 0x7F, 0x51},
		{0x0D, 0x88, 0x80, 0x80, 0x80, 0x00, 0x51},
		{0x0D, 0x09, 0x22, 0x87, 0xFF, 0xFF, 0xFF, 0x7F, 0x01, 0x02, 0x03},
		{0x0C, 0x07, 0x88, 0x80, 0x80, 0x80, 0x00, 0x01, 0x02},
	} {
		_, _ = ParseLRRP(b)
	}
}

func TestParseNumberIsFinite(t *testing.T) {
	for _, s := range []string{"NaN", "Inf", "-inf", "x", ""} {
		if v, err := parseNumber(s); err == nil {
			t.Errorf("%q accepted as %v", s, v)
		}
	}
	if lat, ok := nmeaDeg("52NaN", 2); ok || math.IsNaN(lat) {
		t.Error("NaN minutes accepted")
	}
}
