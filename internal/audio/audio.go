// Package audio reads and writes WAV files and resamples PCM for the vocoder
// (8 kHz, 16-bit, mono).
package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Rate is the vocoder sample rate.
const Rate = 8000

// MaxSeconds is the longest audio Decode accepts.
const MaxSeconds = 600

// ParseWAV decodes a RIFF/WAVE file (PCM 8/16/24/32-bit or IEEE float 32,
// any channel count) into mono float samples and returns the sample rate.
func ParseWAV(b []byte) ([]float64, int, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, errors.New("not a WAV file")
	}
	var format, channels, bits uint16
	var rate uint32
	var data []byte
	for p := 12; p+8 <= len(b); {
		id := string(b[p : p+4])
		body := b[p+8:]
		size := int(min(uint64(binary.LittleEndian.Uint32(b[p+4:])), uint64(len(body))))
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, 0, errors.New("bad fmt chunk")
			}
			format = binary.LittleEndian.Uint16(body[0:])
			channels = binary.LittleEndian.Uint16(body[2:])
			rate = binary.LittleEndian.Uint32(body[4:])
			bits = binary.LittleEndian.Uint16(body[14:])
			if format == 0xFFFE && size >= 26 { // WAVE_FORMAT_EXTENSIBLE: subformat GUID
				format = binary.LittleEndian.Uint16(body[24:])
			}
		case "data":
			data = body[:size]
		}
		p += 8 + size + size%2
	}
	if channels == 0 || rate == 0 || data == nil {
		return nil, 0, errors.New("WAV without format or data")
	}
	if format != 1 && format != 3 {
		return nil, 0, fmt.Errorf("unsupported WAV encoding %d (use PCM)", format)
	}
	bps := int(bits) / 8
	frame := bps * int(channels)
	if bps == 0 || frame == 0 {
		return nil, 0, errors.New("bad WAV sample size")
	}
	n := len(data) / frame
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		var sum float64
		for c := 0; c < int(channels); c++ {
			s := data[i*frame+c*bps:]
			var v float64
			switch {
			case format == 3 && bps == 4:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(s)))
			case bps == 1:
				v = (float64(s[0]) - 128) / 128
			case bps == 2:
				v = float64(int16(binary.LittleEndian.Uint16(s))) / 32768
			case bps == 3:
				v = float64(int32(uint32(s[0])<<8|uint32(s[1])<<16|uint32(s[2])<<24)>>8) / 8388608
			case bps == 4:
				v = float64(int32(binary.LittleEndian.Uint32(s))) / 2147483648
			default:
				return nil, 0, errors.New("unsupported WAV sample size")
			}
			sum += v
		}
		out[i] = sum / float64(channels)
	}
	return out, int(rate), nil
}

// Resample converts mono float samples between rates with a windowed-sinc
// low-pass (cut-off below the lower Nyquist frequency).
func Resample(in []float64, from, to int) []float64 {
	if from == to || len(in) == 0 {
		return append([]float64(nil), in...)
	}
	ratio := float64(to) / float64(from)
	cutoff := 0.45 * math.Min(1, ratio) // fraction of the input rate
	const half = 24                     // taps per side at the input rate
	width := float64(half) / math.Min(1, ratio)
	n := int(float64(len(in)) * ratio)
	out := make([]float64, n)
	for i := range out {
		t := float64(i) / ratio
		lo := int(math.Ceil(t - width))
		hi := int(math.Floor(t + width))
		var acc, norm float64
		for k := lo; k <= hi; k++ {
			if k < 0 || k >= len(in) {
				continue
			}
			x := t - float64(k)
			w := 0.5 + 0.5*math.Cos(math.Pi*x/width) // Hann window
			var s float64
			if x == 0 {
				s = 2 * cutoff
			} else {
				s = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x)
			}
			acc += in[k] * s * w
			norm += s * w
		}
		if norm != 0 {
			out[i] = acc / norm
		}
	}
	return out
}

// ToPCM16 normalises loud material to avoid clipping and converts to int16.
// Quiet material is raised so announcements arrive at a consistent level.
func ToPCM16(in []float64, targetPeak float64) []int16 {
	peak := 0.0
	for _, v := range in {
		if a := math.Abs(v); a > peak {
			peak = a
		}
	}
	gain := 1.0
	if peak > 0 && targetPeak > 0 {
		gain = targetPeak / peak
	}
	out := make([]int16, len(in))
	for i, v := range in {
		x := v * gain * 32767
		if x > 32767 {
			x = 32767
		} else if x < -32768 {
			x = -32768
		}
		out[i] = int16(x)
	}
	return out
}

// Decode turns any supported WAV into 8 kHz mono PCM16 for the vocoder.
func Decode(b []byte) ([]int16, error) {
	s, rate, err := ParseWAV(b)
	if err != nil {
		return nil, err
	}
	if rate < 4000 || rate > 192000 {
		return nil, fmt.Errorf("unsupported sample rate %d Hz", rate)
	}
	if len(s)/rate > MaxSeconds {
		return nil, fmt.Errorf("audio longer than %d minutes", MaxSeconds/60)
	}
	return ToPCM16(Resample(s, rate, Rate), 0.7), nil
}

// EncodeWAV writes 8 kHz mono PCM16 as a WAV file.
func EncodeWAV(pcm []int16) []byte {
	b := make([]byte, 44+2*len(pcm))
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*len(pcm)))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], Rate)
	binary.LittleEndian.PutUint32(b[28:], Rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*len(pcm)))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(v))
	}
	return b
}
