package audio

import (
	"encoding/binary"
	"testing"
)

func TestDecodeRefusesAbsurdFiles(t *testing.T) {
	slow := EncodeWAV(make([]int16, 1000))
	binary.LittleEndian.PutUint32(slow[24:], 1) // 1 Hz would grow 8000 times
	if _, err := Decode(slow); err == nil {
		t.Error("1 Hz accepted")
	}
	if _, err := Decode(EncodeWAV(make([]int16, Rate*(MaxSeconds+1)))); err == nil {
		t.Error("audio over the limit accepted")
	}
	huge := EncodeWAV(make([]int16, 1000))
	binary.LittleEndian.PutUint32(huge[40:], 0xFFFFFFF8) // negative with a 32-bit int
	if s, err := Decode(huge); err != nil || len(s) != 1000 {
		t.Errorf("oversized chunk length: %d samples, %v", len(s), err)
	}
}
