package audio

import "math"

// LevelSpeech evens out decoded radio speech (8 kHz) in place: an AGC lifts
// speech towards -14 dBFS (at most +12 dB; held during pauses so background
// noise is not raised) and a 3 ms look-ahead limiter keeps peaks below -1 dBFS.
// DMR vocoder output typically sits around -20 dBFS with single peaks at full
// scale, which plays back noticeably quieter than other speech on a PC.
func LevelSpeech(pcm []int16) {
	const (
		sr      = 8000.0
		target  = 0.2    // -14 dBFS RMS
		maxGain = 4.0    // +12 dB
		minGain = 0.5    // -6 dB
		gate    = 2.5e-4 // power, -36 dBFS
		ceil    = 0.89   // -1 dBFS
	)
	k := func(s float64) float64 { return 1 - math.Exp(-1/(s*sr)) }
	envK := k(0.05) // 50 ms RMS window
	agDown, agUp := k(0.08), k(1.5)
	n := len(pcm)
	if n == 0 {
		return
	}

	// Pass 1: AGC. Start from the gain the first second of speech wants, so
	// the opening words are not quiet while the AGC settles.
	x := make([]float64, n)
	var e0 float64
	var c0 int
	for i := 0; i < n && i < int(sr); i++ {
		v := float64(pcm[i]) / 32768
		if v*v > gate {
			e0 += v * v
			c0++
		}
	}
	ag := 2.0
	if c0 > 0 {
		ag = clamp(target/math.Sqrt(e0/float64(c0)), minGain, maxGain)
	}
	env := 0.0
	for i, s := range pcm {
		v := float64(s) / 32768
		p := v * v
		env += (p - env) * envK
		if env > gate {
			want := clamp(target/math.Sqrt(env), minGain, maxGain)
			if want < ag {
				ag += (want - ag) * agDown
			} else {
				ag += (want - ag) * agUp
			}
		}
		x[i] = v * ag
	}

	// Pass 2: look-ahead limiter. The required gain at each sample is the
	// minimum over the next L samples, approached smoothly.
	L := int(0.003 * sr)
	need := make([]float64, n)
	for i, v := range x {
		a := math.Abs(v)
		need[i] = 1
		if a > ceil {
			need[i] = ceil / a
		}
	}
	rel := k(0.12)
	g := 1.0
	for i := range x {
		t := 1.0
		for j := i; j < n && j <= i+L; j++ {
			if need[j] < t {
				t = need[j]
			}
		}
		if t < g {
			g = t // the window already reached this peak: no overshoot
		} else {
			g += (t - g) * rel
		}
		v := x[i] * g * 32768
		pcm[i] = int16(clamp(math.Round(v), -32768, 32767))
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
