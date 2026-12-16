package audio

import (
	"math"
	"testing"
)

func rmsDB(p []int16) float64 {
	var e float64
	for _, s := range p {
		e += float64(s) * float64(s)
	}
	return 20 * math.Log10(math.Sqrt(e/float64(len(p)))/32768)
}

func TestLevelSpeech(t *testing.T) {
	// Quiet "speech" (-24 dBFS RMS tone) with one full-scale click, then a pause.
	pcm := make([]int16, 8000*3)
	for i := 0; i < 8000*2; i++ {
		pcm[i] = int16(0.0886 * 32768 * math.Sin(2*math.Pi*440*float64(i)/8000))
	}
	pcm[12000] = 32767
	for i := 8000 * 2; i < len(pcm); i++ {
		pcm[i] = int16(30 * math.Sin(float64(i))) // background noise, -61 dBFS
	}
	before := rmsDB(pcm[4000:8000])
	LevelSpeech(pcm)
	after := rmsDB(pcm[4000:8000])
	if after-before < 8 || after > -12 {
		t.Fatalf("speech %.1f -> %.1f dBFS, want about -14", before, after)
	}
	peak := 0
	for _, s := range pcm {
		if a := int(math.Abs(float64(s))); a > peak {
			peak = a
		}
	}
	if peak > 29492 {
		t.Fatalf("peak %d exceeds the limiter ceiling", peak)
	}
	if n := rmsDB(pcm[8000*2+4000:]); n > -45 {
		t.Fatalf("noise in the pause raised to %.1f dBFS", n)
	}
}
