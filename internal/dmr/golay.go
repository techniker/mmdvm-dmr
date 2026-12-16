package dmr

// Cyclic block codes used by DMR:
//   Golay(20,8,7)   slot type (shortened Golay(23,12) plus parity bit)
//   Golay(23,12,7)  AMBE B word
//   Golay(24,12,8)  AMBE A word
//   QR(16,7,6)      EMB (quadratic residue (15,7) code plus parity bit)
// Syndromes are computed by polynomial division; error patterns come from
// the precomputed tables in fec_tables.go.

const (
	golayGen = 0xC75 // g(x) of the (23,12) Golay code
	qrGen    = 0x139 // g(x) of the (15,7) QR code
)

var (
	golay23127Enc [4096]uint32 // 24-bit aligned (bit 0 clear) systematic codewords
	golay24128Enc [4096]uint32 // as above with the even parity bit in bit 0
	golay2087Enc  [256]uint16  // parity bytes for the slot type, low byte first
	qr1676Enc     [128]uint16  // complete 16-bit codewords
)

func init() {
	for d := uint32(0); d < 4096; d++ {
		cw := d<<11 | golaySyndrome(d<<11)
		golay23127Enc[d] = cw << 1
		golay24128Enc[d] = cw<<1 | uint32(popcount32(cw)&1)
	}
	for d := uint32(0); d < 256; d++ {
		p := golaySyndrome(d << 11) // 11 parity bits
		par := uint32(popcount32(d<<11|p) & 1)
		lo := uint16(p >> 3)
		hi := uint16((p&7)<<5 | par<<4)
		golay2087Enc[d] = lo | hi<<8
	}
	for d := uint32(0); d < 128; d++ {
		cw := d<<8 | qrSyndrome(d<<8)
		qr1676Enc[d] = uint16(cw<<1 | uint32(popcount32(cw)&1))
	}
}

// golaySyndrome returns pattern mod g(x) for patterns of up to 23 bits.
func golaySyndrome(pattern uint32) uint32 {
	pattern &= 0x7FFFFF
	for bit := 22; bit >= 11; bit-- {
		if pattern&(1<<uint(bit)) != 0 {
			pattern ^= golayGen << uint(bit-11)
		}
	}
	return pattern
}

// qrSyndrome returns pattern mod g(x) for patterns of up to 15 bits.
func qrSyndrome(pattern uint32) uint32 {
	pattern &= 0x7FFF
	for bit := 14; bit >= 8; bit-- {
		if pattern&(1<<uint(bit)) != 0 {
			pattern ^= qrGen << uint(bit-8)
		}
	}
	return pattern
}

// golay23127Decode corrects a 23-bit word and returns the 12 data bits and
// the number of corrected bits.
func golay23127DecodeWord(code uint32) (uint32, int) {
	code &= 0x7FFFFF
	e := golay23127Decode[golaySyndrome(code)]
	return (code ^ e) >> 11, popcount32(e)
}

// golay24128DecodeWord decodes a 24-bit word. valid is false when the
// error pattern is detectable but not correctable (as in MMDVMHost).
func golay24128DecodeWord(in uint32) (data uint32, valid bool) {
	in &= 0xFFFFFF
	syn := golaySyndrome(in >> 1)
	out := in ^ golay23127Decode[syn]<<1
	valid = popcount32(syn) < 3 || popcount32(out)&1 == 0
	return out >> 12, valid
}

// golay2087Encode returns the 20-bit slot type codeword for 8 data bits,
// left aligned in 3 bytes (low nibble of the third byte unused).
func golay2087Encode(v uint8) [3]byte {
	ck := golay2087Enc[v]
	return [3]byte{v, byte(ck), byte(ck >> 8)}
}

// golay2087Decode decodes a slot type word (only the first 19 bits are
// used, as in MMDVMHost) and returns the data byte and corrected bit count.
func golay2087Decode(d [3]byte) (uint8, int) {
	code := uint32(d[0])<<11 | uint32(d[1])<<3 | uint32(d[2])>>5
	e := golay1987Decode[golaySyndrome(code)]
	return uint8((code ^ e) >> 11), popcount32(e)
}

// qr1676Decode decodes an EMB word (first 15 bits) and returns the 7 data
// bits and the corrected bit count.
func qr1676Decode(w uint16) (uint8, int) {
	code := uint32(w >> 1)
	e := uint32(qr1576Decode[qrSyndrome(code)])
	return uint8((code ^ e) >> 8), popcount32(e)
}
