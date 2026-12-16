package dmrdata

import (
	"strings"
	"unicode/utf8"
)

// Defined short data formats (DD format, ETSI TS 102 361-1).
const (
	DDBinary   = 0x00
	DDBCD      = 0x01
	DD7Bit     = 0x02
	DDISO88591 = 0x03
	DDUTF8     = 0x12
	DDUTF16    = 0x13
	DDUTF16BE  = 0x14
	DDUTF16LE  = 0x15
	DDUTF32    = 0x16
	DDUTF32BE  = 0x17
	DDUTF32LE  = 0x18
)

// DecodeShortDataText decodes defined short data user data as text for the
// character formats that map unambiguously to Unicode. ok is false for
// binary and unsupported formats.
func DecodeShortDataText(format uint8, b []byte) (string, bool) {
	var s string
	switch format {
	case DDBCD:
		var sb strings.Builder
		for _, c := range b {
			for _, n := range []byte{c >> 4, c & 0xF} {
				if n <= 9 {
					sb.WriteByte('0' + n)
				}
			}
		}
		s = sb.String()
	case DD7Bit:
		// Packed 7-bit characters, MSB first.
		var sb strings.Builder
		bits := len(b) * 8
		for i := 0; i+7 <= bits; i += 7 {
			var c byte
			for k := 0; k < 7; k++ {
				p := i + k
				c = c<<1 | (b[p/8]>>(7-uint(p%8)))&1
			}
			sb.WriteByte(c)
		}
		s = sb.String()
	case DDISO88591:
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		s = string(r)
	case DDUTF8:
		if !utf8.Valid(b) {
			return "", false
		}
		s = string(b)
	case DDUTF16, DDUTF16BE:
		if format == DDUTF16 && len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
			s = decodeUTF16(b[2:], false)
		} else {
			if format == DDUTF16 && len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
				b = b[2:]
			}
			s = decodeUTF16(b, true)
		}
	case DDUTF16LE:
		s = decodeUTF16(b, false)
	case DDUTF32, DDUTF32BE, DDUTF32LE:
		le := format == DDUTF32LE
		if format == DDUTF32 && len(b) >= 4 && b[0] == 0xFF && b[1] == 0xFE && b[2] == 0 && b[3] == 0 {
			le, b = true, b[4:]
		}
		var r []rune
		for i := 0; i+3 < len(b); i += 4 {
			var v uint32
			if le {
				v = uint32(b[i]) | uint32(b[i+1])<<8 | uint32(b[i+2])<<16 | uint32(b[i+3])<<24
			} else {
				v = uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
			}
			r = append(r, rune(v))
		}
		s = string(r)
	default:
		return "", false
	}
	return strings.TrimRight(s, "\x00"), true
}
