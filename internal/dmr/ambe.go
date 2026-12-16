package dmr

// AMBE+2 voice frames. A voice burst carries three 72-bit frames: bits
// 0..71, 72..107 + 156..191 and 192..263. Within a frame the A word
// (Golay(24,12)), the B word (Golay(23,12), scrambled with a PRNG
// sequence seeded by the A data) and the 25 unprotected C bits are
// interleaved as below.

var (
	ambeAPos = [24]uint8{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44,
		48, 52, 56, 60, 64, 68, 1, 5, 9, 13, 17, 21}
	ambeBPos = [23]uint8{25, 29, 33, 37, 41, 45, 49, 53, 57, 61, 65, 69,
		2, 6, 10, 14, 18, 22, 26, 30, 34, 38, 42}
	ambeCPos = [25]uint8{46, 50, 54, 58, 62, 66, 70, 3, 7, 11, 15, 19,
		23, 27, 31, 35, 39, 43, 47, 51, 55, 59, 63, 67, 71}
)

// SilenceAMBE is an AMBE+2 silence frame (with FEC).
var SilenceAMBE = [9]byte{0xB9, 0xE8, 0x81, 0x52, 0x61, 0x73, 0x00, 0x2A, 0x6B}

// ExtractAMBE returns the three 72-bit AMBE frames of a voice burst.
func ExtractAMBE(b []byte) [3][9]byte {
	var f [3][9]byte
	if !isBurst(b) {
		return f
	}
	copy(f[0][:], b[0:9])
	copy(f[1][0:4], b[9:13])
	f[1][4] = b[13]&0xF0 | b[19]&0x0F
	copy(f[1][5:9], b[20:24])
	copy(f[2][:], b[24:33])
	return f
}

// InsertAMBE writes three AMBE frames into a voice burst, leaving the
// sync / EMB field untouched.
func InsertAMBE(b []byte, f [3][9]byte) {
	if !isBurst(b) {
		return
	}
	copy(b[0:9], f[0][:])
	copy(b[9:13], f[1][0:4])
	b[13] = b[13]&0x0F | f[1][4]&0xF0
	b[19] = b[19]&0xF0 | f[1][4]&0x0F
	copy(b[20:24], f[1][5:9])
	copy(b[24:33], f[2][:])
}

func ambeWords(f *[9]byte) (a, b uint32) {
	for i, p := range ambeAPos {
		a |= uint32(getBit(f[:], int(p))) << (23 - uint(i))
	}
	for i, p := range ambeBPos {
		b |= uint32(getBit(f[:], int(p))) << (22 - uint(i))
	}
	return a, b
}

// ambeRegen returns the corrected A and B words and the error count, as
// in MMDVMHost's CAMBEFEC::regenerateDMR. mute is set when the frame
// should be replaced by silence (invalid A word or too many errors).
func ambeRegen(a, b uint32) (na, nb uint32, errs int, mute bool) {
	data, valid := golay24128DecodeWord(a)
	na = golay24128Enc[data]
	p := ambePRNG[data] >> 1
	datb, _ := golay23127DecodeWord(b ^ p)
	nb = golay23127Enc[datb]>>1 ^ p
	if !valid {
		return na, nb, 10, true
	}
	ea := popcount32(na ^ a)
	eb := popcount32(nb ^ b)
	mute = ea >= 4 || (ea+eb >= 6 && ea >= 2)
	return na, nb, ea + eb, mute
}

// AMBEErrors returns the number of bit errors corrected in the A and B
// words of an AMBE frame (10 for an uncorrectable A word), as used for BER.
func AMBEErrors(f [9]byte) int {
	a, b := ambeWords(&f)
	_, _, e, _ := ambeRegen(a, b)
	return e
}

// RegenerateAMBE returns f with its A and B words corrected, or with the
// MMDVMHost replacement frame if too many errors were found, plus the
// error count as AMBEErrors.
func RegenerateAMBE(f [9]byte) ([9]byte, int) {
	a, b := ambeWords(&f)
	na, nb, e, mute := ambeRegen(a, b)
	if mute {
		na, nb = 0xF00292, 0x0E0B20
		for _, p := range ambeCPos {
			setBit(f[:], int(p), 0)
		}
	}
	for i, p := range ambeAPos {
		setBit(f[:], int(p), byte(na>>(23-uint(i)))&1)
	}
	for i, p := range ambeBPos {
		setBit(f[:], int(p), byte(nb>>(22-uint(i)))&1)
	}
	return f, e
}
