package audio

import (
	"math"
	"testing"
)

func tone(rate int, hz float64, secs float64) []float64 {
	n := int(float64(rate) * secs)
	out := make([]float64, n)
	for i := range out {
		out[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/float64(rate))
	}
	return out
}

func power(s []float64) float64 {
	var p float64
	for _, v := range s[len(s)/4 : 3*len(s)/4] {
		p += v * v
	}
	return p / float64(len(s)/2)
}

func TestResampleKeepsInBandAndRejectsAlias(t *testing.T) {
	in := Resample(tone(48000, 1000, 0.5), 48000, 8000)
	if len(in) != 4000 || power(in) < 0.1 {
		t.Fatalf("1 kHz lost: len %d power %.3f", len(in), power(in))
	}
	alias := Resample(tone(48000, 7000, 0.5), 48000, 8000) // would alias to 1 kHz
	if power(alias) > 0.002 {
		t.Fatalf("7 kHz not filtered: %.4f", power(alias))
	}
}

func TestWAVRoundTrip(t *testing.T) {
	pcm := ToPCM16(tone(8000, 440, 0.2), 0.5)
	got, err := Decode(EncodeWAV(pcm))
	if err != nil || len(got) != len(pcm) {
		t.Fatalf("decode: %v len %d", err, len(got))
	}
}
