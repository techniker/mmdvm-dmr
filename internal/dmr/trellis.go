package dmr

// Rate 3/4 trellis code: 48 tribits plus a flush tribit, 8-state encoder,
// 16-point constellation, 98 interleaved dibits.

var trellisInterleave = [98]uint8{
	0, 1, 8, 9, 16, 17, 24, 25, 32, 33, 40, 41, 48, 49, 56, 57, 64, 65, 72, 73, 80, 81, 88, 89, 96, 97,
	2, 3, 10, 11, 18, 19, 26, 27, 34, 35, 42, 43, 50, 51, 58, 59, 66, 67, 74, 75, 82, 83, 90, 91,
	4, 5, 12, 13, 20, 21, 28, 29, 36, 37, 44, 45, 52, 53, 60, 61, 68, 69, 76, 77, 84, 85, 92, 93,
	6, 7, 14, 15, 22, 23, 30, 31, 38, 39, 46, 47, 54, 55, 62, 63, 70, 71, 78, 79, 86, 87, 94, 95,
}

var trellisEncode = [64]uint8{
	0, 8, 4, 12, 2, 10, 6, 14,
	4, 12, 2, 10, 6, 14, 0, 8,
	1, 9, 5, 13, 3, 11, 7, 15,
	5, 13, 3, 11, 7, 15, 1, 9,
	3, 11, 7, 15, 1, 9, 5, 13,
	7, 15, 1, 9, 5, 13, 3, 11,
	2, 10, 6, 14, 0, 8, 4, 12,
	6, 14, 0, 8, 4, 12, 2, 10,
}

// Constellation point -> dibit pair; dibits are coded as the symbol index
// 0:+1 1:+3 2:-1 3:-3, i.e. the two on-air bits.
var trellisPoints = [16][2]int8{
	{+1, -1}, {-1, -1}, {+3, -3}, {-3, -3}, {-3, -1}, {+3, -1}, {-1, -3}, {+1, -3},
	{-3, +3}, {+3, +3}, {-1, +1}, {+1, +1}, {+1, +3}, {-1, +3}, {+3, +1}, {-3, +1},
}

// pointOf maps a pair of symbols (index (s1+3)/2*4 + (s2+3)/2) to a point.
var pointOf [16]int8

func init() {
	for i := range pointOf {
		pointOf[i] = -1
	}
	for p, d := range trellisPoints {
		pointOf[symIdx(d[0])*4+symIdx(d[1])] = int8(p)
	}
}

func symIdx(s int8) int { return int(s+3) / 2 }

func symbolFromBits(b1, b2 byte) int8 {
	switch {
	case b1 == 0 && b2 == 1:
		return +3
	case b1 == 0 && b2 == 0:
		return +1
	case b1 == 1 && b2 == 0:
		return -1
	}
	return -3
}

func bitsFromSymbol(s int8) (byte, byte) {
	switch s {
	case +3:
		return 0, 1
	case +1:
		return 0, 0
	case -1:
		return 1, 0
	}
	return 1, 1
}

func trellisCheck(points *[49]uint8, tribits *[49]uint8) int {
	state := uint8(0)
	for i := 0; i < 49; i++ {
		tribits[i] = 9
		for j := uint8(0); j < 8; j++ {
			if points[i] == trellisEncode[state*8+j] {
				tribits[i] = j
				break
			}
		}
		if tribits[i] == 9 {
			return i
		}
		state = tribits[i]
	}
	if tribits[48] != 0 {
		return 48
	}
	return 999
}

func tribitsToBytes(t *[49]uint8, out *[18]byte) {
	*out = [18]byte{}
	for i := 0; i < 48; i++ {
		n := i * 3
		setBit(out[:], n, t[i]>>2&1)
		setBit(out[:], n+1, t[i]>>1&1)
		setBit(out[:], n+2, t[i]&1)
	}
}

// DecodeRate34 decodes a rate 3/4 data burst into 18 bytes.
func DecodeRate34(b []byte) ([18]byte, bool) {
	out, _, ok := DecodeRate34Errors(b)
	return out, ok
}

// InfoBitPos returns the burst bit index of info bit i (0..195).
func InfoBitPos(i int) int { return infoBitPos(i) }

// InfoBits is the number of info bits in a burst (both halves around the sync).
const InfoBits = 196

// DecodeRate34Errors is DecodeRate34 that also reports the number of bit
// errors the trellis decoder corrected.
func DecodeRate34Errors(b []byte) ([18]byte, int, bool) {
	var out [18]byte
	if !isBurst(b) {
		return out, 0, false
	}
	var dibits [98]int8
	for i := 0; i < 98; i++ {
		b1 := getBit(b, infoBitPos(i*2))
		b2 := getBit(b, infoBitPos(i*2+1))
		dibits[trellisInterleave[i]] = symbolFromBits(b1, b2)
	}
	var points [49]uint8
	for i := 0; i < 49; i++ {
		p := pointOf[symIdx(dibits[i*2])*4+symIdx(dibits[i*2+1])]
		if p < 0 {
			p = 0 // unreachable: every symbol pair is a constellation point
		}
		points[i] = uint8(p)
	}
	var tribits [49]uint8
	if trellisCheck(&points, &tribits) == 999 {
		tribitsToBytes(&tribits, &out)
		return out, 0, true
	}
	errs := trellisViterbi(&dibits, &tribits)
	if errs > trellisMaxErrors {
		return out, errs, false
	}
	tribitsToBytes(&tribits, &out)
	return out, errs, true
}

// trellisMaxErrors is the largest number of corrected bit errors (of 196)
// for which a Viterbi decode is still trusted. Data blocks carry CRCs on top.
const trellisMaxErrors = 24

// dibitBitErrors counts differing bits between two symbols (Gray coded).
func dibitBitErrors(a, b int8) int {
	a1, a2 := bitsFromSymbol(a)
	b1, b2 := bitsFromSymbol(b)
	return int(a1^b1) + int(a2^b2)
}

// trellisViterbi finds the most likely tribit sequence for the received
// (deinterleaved) dibits: hard-decision Viterbi over the 8-state encoder,
// starting and ending (flush tribit 0) in state 0. Returns the number of
// bit errors on the chosen path.
func trellisViterbi(dibits *[98]int8, tribits *[49]uint8) int {
	const inf = 1 << 30
	var metric [8]int
	for i := 1; i < 8; i++ {
		metric[i] = inf
	}
	var from [49][8]uint8 // previous state for each step and state
	for i := 0; i < 49; i++ {
		var next [8]int
		for j := range next {
			next[j] = inf
		}
		r0, r1 := dibits[i*2], dibits[i*2+1]
		for st := 0; st < 8; st++ {
			if metric[st] == inf {
				continue
			}
			for t := 0; t < 8; t++ {
				if i == 48 && t != 0 {
					break // flush tribit
				}
				pt := trellisPoints[trellisEncode[st*8+t]]
				m := metric[st] + dibitBitErrors(r0, pt[0]) + dibitBitErrors(r1, pt[1])
				if m < next[t] { // the new state is the input tribit
					next[t] = m
					from[i][t] = uint8(st)
				}
			}
		}
		metric = next
	}
	st := uint8(0)
	for i := 48; i >= 0; i-- {
		tribits[i] = st
		st = from[i][st]
	}
	return metric[0]
}

// EncodeRate34 trellis encodes 18 bytes into the info bits of b.
func EncodeRate34(p [18]byte, b []byte) {
	if !isBurst(b) {
		return
	}
	var dibits [98]int8
	state := uint8(0)
	for i := 0; i < 49; i++ {
		var t uint8
		if i < 48 {
			n := i * 3
			t = getBit(p[:], n)<<2 | getBit(p[:], n+1)<<1 | getBit(p[:], n+2)
		}
		pt := trellisEncode[state*8+t]
		state = t
		dibits[i*2] = trellisPoints[pt][0]
		dibits[i*2+1] = trellisPoints[pt][1]
	}
	for i := 0; i < 98; i++ {
		b1, b2 := bitsFromSymbol(dibits[trellisInterleave[i]])
		setBit(b, infoBitPos(i*2), b1)
		setBit(b, infoBitPos(i*2+1), b2)
	}
}

// DecodeRate12 decodes a rate 1/2 data burst (BPTC(196,96)).
func DecodeRate12(b []byte) ([12]byte, bool) { return BPTCDecode(b) }

// EncodeRate12 encodes a rate 1/2 data block.
func EncodeRate12(p [12]byte, b []byte) { BPTCEncode(p, b) }

// rate1Pos maps payload bit i (0..191) to its info bit (4 reserved bits
// 96..99 are skipped).
func rate1Pos(i int) int {
	if i >= 96 {
		i += 4
	}
	return infoBitPos(i)
}

// DecodeRate1 extracts the 24 uncoded bytes of a rate 1 data burst. There
// is no FEC; ok only reports that b is long enough.
func DecodeRate1(b []byte) ([24]byte, bool) {
	var out [24]byte
	if !isBurst(b) {
		return out, false
	}
	for i := 0; i < 192; i++ {
		out[i>>3] |= getBit(b, rate1Pos(i)) << (7 - uint(i&7))
	}
	return out, true
}

// EncodeRate1 writes 24 bytes into a rate 1 data burst (reserved bits 0).
func EncodeRate1(p [24]byte, b []byte) {
	if !isBurst(b) {
		return
	}
	for i := 0; i < 192; i++ {
		setBit(b, rate1Pos(i), getBit(p[:], i))
	}
	for i := 96; i < 100; i++ {
		setBit(b, infoBitPos(i), 0)
	}
}
