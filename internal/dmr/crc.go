package dmr

// Reed-Solomon(12,9) over GF(2^8), generator polynomial with roots
// alpha^1..alpha^3, used for full LC parity.

var (
	gfExp [512]byte
	gfLog [256]byte
)

var rsPoly = [3]byte{64, 56, 14} // generator coefficients (x^3 term is 1)

var (
	crc16Table [256]uint16 // CCITT, poly 0x1021, MSB first
	crc32Table [256]uint32 // poly 0x04C11DB7, MSB first
	crc9Table  [256]uint16 // poly 0x059 (9 bit), MSB first
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}

	for i := 0; i < 256; i++ {
		c16 := uint16(i) << 8
		c32 := uint32(i) << 24
		c9 := uint16(i) << 1
		for j := 0; j < 8; j++ {
			if c16&0x8000 != 0 {
				c16 = c16<<1 ^ 0x1021
			} else {
				c16 <<= 1
			}
			if c32&0x80000000 != 0 {
				c32 = c32<<1 ^ 0x04C11DB7
			} else {
				c32 <<= 1
			}
			if c9&0x100 != 0 {
				c9 = (c9<<1 ^ 0x059) & 0x1FF
			} else {
				c9 = c9 << 1 & 0x1FF
			}
		}
		crc16Table[i], crc32Table[i], crc9Table[i] = c16, c32, c9
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

// RS129Encode returns the three RS(12,9) parity bytes for data, in
// transmission order (LC bytes 9, 10, 11), before any CRC mask.
func RS129Encode(data [9]byte) [3]byte {
	var p [3]byte
	for _, d := range data {
		fb := d ^ p[2]
		p[2] = p[1] ^ gfMul(rsPoly[2], fb)
		p[1] = p[0] ^ gfMul(rsPoly[1], fb)
		p[0] = gfMul(rsPoly[0], fb)
	}
	return [3]byte{p[2], p[1], p[0]}
}

// rs129Check verifies the parity of a 12 byte LC (mask already removed).
func rs129Check(lc *[12]byte) bool {
	var d [9]byte
	copy(d[:], lc[:9])
	p := RS129Encode(d)
	return p[0] == lc[9] && p[1] == lc[10] && p[2] == lc[11]
}

// CRC16CCITT returns the inverted CRC-CCITT (init 0, poly 0x1021) used by
// DMR headers, CSBKs and rate 1/2 data. It is transmitted big endian; the
// caller XORs the PDU specific mask.
func CRC16CCITT(data []byte) uint16 {
	var c uint16
	for _, b := range data {
		c = c<<8 ^ crc16Table[byte(c>>8)^b]
	}
	return ^c
}

// CRC9 returns the inverted 9-bit CRC of a confirmed data block (ETSI
// B.3.10): computed over the block's user data bytes (including the
// CRC-32 for the last block) followed by the 7-bit serial number. The
// caller XORs the rate specific mask (MaskRate12DataCRC9 etc).
func CRC9(data []byte, serial uint8) uint16 {
	var c uint16
	for _, b := range data {
		c = (c<<8 ^ crc9Table[byte(c>>1)^b]) & 0x1FF
	}
	for i := 6; i >= 0; i-- {
		bit := uint16(serial>>uint(i)) & 1
		top := c >> 8 & 1
		c = c << 1 & 0x1FF
		if bit^top != 0 {
			c ^= 0x059
		}
	}
	return ^c & 0x1FF
}

// CRC32Data returns the packet data CRC-32 (ETSI B.3.9): poly 0x04C11DB7,
// init 0, no final XOR, MSB first, computed over the data taken as 16-bit
// words with the two bytes swapped (an odd trailing byte stays in place).
// The four CRC octets are transmitted least significant byte first, i.e.
// binary.LittleEndian.PutUint32(dst, crc).
func CRC32Data(data []byte) uint32 {
	var c uint32
	n := len(data)
	for i := 0; i < n; i++ {
		j := i ^ 1
		if j >= n {
			j = i
		}
		c = c<<8 ^ crc32Table[byte(c>>24)^data[j]]
	}
	return c
}

// crc5 is the embedded LC checksum: sum of the 9 LC bytes modulo 31.
func crc5(lc *[9]byte) uint8 {
	s := 0
	for _, b := range lc {
		s += int(b)
	}
	return uint8(s % 31)
}
