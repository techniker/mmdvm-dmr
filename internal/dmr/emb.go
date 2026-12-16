package dmr

// EMB: 16 bits (CC, PI, LCSS; QR(16,7,6)) split around the embedded
// signalling in voice bursts B-F, at burst bits 108..115 and 148..155.

// EMB is the decoded embedded signalling header of voice bursts B-F.
type EMB struct {
	CC   uint8
	PI   bool
	LCSS uint8 // 0 single, 1 first, 2 last, 3 continuation fragment
}

// LCSS values.
const (
	LCSSSingle uint8 = 0
	LCSSFirst  uint8 = 1
	LCSSLast   uint8 = 2
	LCSSCont   uint8 = 3
)

// maxEMBErrors is the largest number of corrected bits accepted.
const maxEMBErrors = 2

// DecodeEMB decodes the EMB of a voice burst B-F.
func DecodeEMB(b []byte) (EMB, bool) {
	if !isBurst(b) {
		return EMB{}, false
	}
	w := uint16(b[13]<<4|b[14]>>4)<<8 | uint16(b[18]<<4|b[19]>>4)
	v, errs := qr1676Decode(w)
	return EMB{CC: v >> 3, PI: v&0x04 != 0, LCSS: v & 0x03}, errs <= maxEMBErrors
}

// EncodeEMB writes the EMB into a voice burst.
func EncodeEMB(e EMB, b []byte) {
	if !isBurst(b) {
		return
	}
	v := (e.CC&0x0F)<<3 | e.LCSS&0x03
	if e.PI {
		v |= 0x04
	}
	w := qr1676Enc[v]
	hi, lo := byte(w>>8), byte(w)
	b[13] = b[13]&0xF0 | hi>>4
	b[14] = b[14]&0x0F | hi<<4
	b[18] = b[18]&0xF0 | lo>>4
	b[19] = b[19]&0x0F | lo<<4
}

// GetEmbedded returns the 32-bit embedded signalling fragment of a voice
// burst B-F (burst bits 116..147).
func GetEmbedded(b []byte) [4]byte {
	if !isBurst(b) {
		return [4]byte{}
	}
	return [4]byte{
		b[14]<<4 | b[15]>>4,
		b[15]<<4 | b[16]>>4,
		b[16]<<4 | b[17]>>4,
		b[17]<<4 | b[18]>>4,
	}
}

// SetEmbedded writes a 32-bit embedded signalling fragment.
func SetEmbedded(b []byte, f [4]byte) {
	if !isBurst(b) {
		return
	}
	b[14] = b[14]&0xF0 | f[0]>>4
	b[15] = f[0]<<4 | f[1]>>4
	b[16] = f[1]<<4 | f[2]>>4
	b[17] = f[2]<<4 | f[3]>>4
	b[18] = b[18]&0x0F | f[3]<<4
}
