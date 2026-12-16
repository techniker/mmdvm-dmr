package dmrdata

// CRC-9 data block continuation masks (ETSI TS 102 361-1 B.3.12).
const (
	crc9MaskRate12 = 0x0F0
	crc9MaskRate34 = 0x1FF
	crc9MaskRate1  = 0x10F
)

// crc9 computes the confirmed data block CRC-9 (ETSI TS 102 361-1 B.3.10):
// generator x^9+x^6+x^4+x^3+1, MSB first over the block user octets (for the
// last block including the CRC-32 octets as transmitted) followed by the 7-bit
// data block serial number. The register is inverted and XOR-ed with the
// rate-dependent mask.
func crc9(data []byte, serial uint8, mask uint16) uint16 {
	var reg uint16
	feed := func(bit uint16) {
		top := (reg >> 8) & 1
		reg = (reg << 1) & 0x1FF
		if top^bit != 0 {
			reg ^= 0x059
		}
	}
	for _, b := range data {
		for i := 7; i >= 0; i-- {
			feed(uint16(b>>uint(i)) & 1)
		}
	}
	for i := 6; i >= 0; i-- {
		feed(uint16(serial>>uint(i)) & 1)
	}
	return (^reg & 0x1FF) ^ mask
}

// crc32 computes the DMR packet data CRC-32 (ETSI TS 102 361-1 B.3.9):
// generator 0x04C11DB7, zero preset, no final XOR. The octets are processed
// in 16-bit little-endian word order (odd/even octets swapped), each octet
// MSB first. The value is transmitted least significant octet first.
func crc32(data []byte) uint32 {
	var reg uint32
	feed := func(b byte) {
		for i := 0; i < 8; i++ {
			bit := uint32(b>>uint(7-i)) & 1
			top := reg >> 31
			reg <<= 1
			if top^bit != 0 {
				reg ^= 0x04C11DB7
			}
		}
	}
	n := len(data)
	for i := 0; i+1 < n; i += 2 {
		feed(data[i+1])
		feed(data[i])
	}
	if n%2 == 1 {
		feed(data[n-1])
	}
	return reg
}

// ipChecksum is the RFC 1071 one's complement sum used for the IPv4 header.
func ipChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = sum&0xFFFF + sum>>16
	}
	return ^uint16(sum)
}
