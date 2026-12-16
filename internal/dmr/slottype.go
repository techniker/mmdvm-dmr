package dmr

// Slot type: 20 bits (colour code, data type; Golay(20,8,7)) split around
// the sync in data bursts at burst bits 98..107 and 156..165.

// maxSlotTypeErrors is the largest number of corrected bits accepted.
const maxSlotTypeErrors = 3

// DecodeSlotType decodes the colour code and data type of a data burst.
func DecodeSlotType(b []byte) (cc uint8, dt DataType, ok bool) {
	if !isBurst(b) {
		return 0, 0, false
	}
	var st [3]byte
	st[0] = b[12]<<2&0xFC | b[13]>>6&0x03
	st[1] = b[13]<<2&0xC0 | b[19]<<2&0x3C | b[20]>>6&0x03
	st[2] = b[20] << 2 & 0xF0
	v, errs := golay2087Decode(st)
	return v >> 4, DataType(v & 0x0F), errs <= maxSlotTypeErrors
}

// EncodeSlotType writes the slot type into a data burst.
func EncodeSlotType(b []byte, cc uint8, dt DataType) {
	if !isBurst(b) {
		return
	}
	st := golay2087Encode(cc<<4 | uint8(dt)&0x0F)
	b[12] = b[12]&0xC0 | st[0]>>2&0x3F
	b[13] = b[13]&0x0F | st[0]<<6&0xC0 | st[1]>>2&0x30
	b[19] = b[19]&0xF0 | st[1]>>2&0x0F
	b[20] = b[20]&0x03 | st[1]<<6&0xC0 | st[2]>>2&0x3C
}
