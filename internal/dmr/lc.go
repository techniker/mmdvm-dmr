package dmr

import (
	"strings"
	"unicode/utf8"
)

// FLCO is the full link control opcode.
type FLCO uint8

const (
	FLCOGroup             FLCO = 0
	FLCOPrivate           FLCO = 3
	FLCOTalkerAliasHeader FLCO = 4
	FLCOTalkerAlias1      FLCO = 5
	FLCOTalkerAlias2      FLCO = 6
	FLCOTalkerAlias3      FLCO = 7
	FLCOGPSInfo           FLCO = 8
)

// Service option bits.
const (
	OptEmergency uint8 = 0x80
	OptPrivacy   uint8 = 0x40
	OptBroadcast uint8 = 0x08
	OptOVCM      uint8 = 0x04
)

// LC is a voice channel user link control (72 bits).
type LC struct {
	PF      bool
	FLCO    FLCO
	FID     uint8
	Options uint8 // service options; bit7 = emergency, bit6 = privacy
	Dst     uint32
	Src     uint32
}

// Emergency reports the emergency service option.
func (lc LC) Emergency() bool { return lc.Options&OptEmergency != 0 }

// Bytes returns the 9 byte LC.
func (lc LC) Bytes() [9]byte {
	var b [9]byte
	b[0] = byte(lc.FLCO) & 0x3F
	if lc.PF {
		b[0] |= 0x80
	}
	b[1] = lc.FID
	b[2] = lc.Options
	b[3], b[4], b[5] = byte(lc.Dst>>16), byte(lc.Dst>>8), byte(lc.Dst)
	b[6], b[7], b[8] = byte(lc.Src>>16), byte(lc.Src>>8), byte(lc.Src)
	return b
}

// ParseLC interprets 9 bytes as a voice channel user LC.
func ParseLC(b [9]byte) LC {
	return LC{
		PF:      b[0]&0x80 != 0,
		FLCO:    FLCO(b[0] & 0x3F),
		FID:     b[1],
		Options: b[2],
		Dst:     uint32(b[3])<<16 | uint32(b[4])<<8 | uint32(b[5]),
		Src:     uint32(b[6])<<16 | uint32(b[7])<<8 | uint32(b[8]),
	}
}

func fullLCMask(dt DataType) (byte, bool) {
	switch dt {
	case DTVoiceLCHeader:
		return 0x96, true
	case DTTerminatorLC:
		return 0x99, true
	}
	return 0, false
}

// DecodeFullLCRaw decodes the 9 LC bytes of a voice LC header or terminator
// burst (BPTC + RS(12,9) with the data type mask).
func DecodeFullLCRaw(burst []byte, dt DataType) ([9]byte, bool) {
	var lc [9]byte
	mask, ok := fullLCMask(dt)
	if !ok {
		return lc, false
	}
	p, _ := BPTCDecode(burst)
	p[9] ^= mask
	p[10] ^= mask
	p[11] ^= mask
	if !rs129Check(&p) {
		return lc, false
	}
	copy(lc[:], p[:9])
	return lc, true
}

// DecodeFullLC decodes the LC of a voice LC header or terminator burst.
func DecodeFullLC(burst []byte, dt DataType) (LC, bool) {
	raw, ok := DecodeFullLCRaw(burst, dt)
	if !ok {
		return LC{}, false
	}
	return ParseLC(raw), true
}

// EncodeFullLCRaw writes 9 LC bytes with RS(12,9) parity into the info bits
// of a voice LC header (DTVoiceLCHeader) or terminator (DTTerminatorLC).
// Slot type and sync are left to the caller.
func EncodeFullLCRaw(lc [9]byte, dt DataType, burst []byte) {
	mask, ok := fullLCMask(dt)
	if !ok {
		return
	}
	var p [12]byte
	copy(p[:], lc[:])
	par := RS129Encode(lc)
	p[9], p[10], p[11] = par[0]^mask, par[1]^mask, par[2]^mask
	BPTCEncode(p, burst)
}

// EncodeFullLC writes lc into the info bits of a voice LC header or
// terminator burst.
func EncodeFullLC(lc LC, dt DataType, burst []byte) {
	EncodeFullLCRaw(lc.Bytes(), dt, burst)
}

// ParseGPSInfoLC decodes an ETSI GPS info LC (FLCO 8): 3-bit position
// error, 25-bit longitude and 24-bit latitude, two's complement.
func ParseGPSInfoLC(lc [9]byte) (lat, lon float64, ok bool) {
	if FLCO(lc[0]&0x3F) != FLCOGPSInfo {
		return 0, 0, false
	}
	// bits 23..47 longitude, 48..71 latitude
	rawLon := (uint32(lc[2])&0x01)<<24 | uint32(lc[3])<<16 | uint32(lc[4])<<8 | uint32(lc[5])
	rawLat := uint32(lc[6])<<16 | uint32(lc[7])<<8 | uint32(lc[8])
	ilon := int32(rawLon<<7) >> 7
	ilat := int32(rawLat<<8) >> 8
	lon = float64(ilon) * 360.0 / (1 << 25)
	lat = float64(ilat) * 180.0 / (1 << 24)
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

// GPSInfoLC builds an ETSI GPS info LC. posErr is the 3-bit position error
// code (7 = not known).
func GPSInfoLC(lat, lon float64, posErr uint8) [9]byte {
	var b [9]byte
	b[0] = byte(FLCOGPSInfo)
	ilon := uint32(int32(lon*(1<<25)/360.0)) & 0x1FFFFFF
	ilat := uint32(int32(lat*(1<<24)/180.0)) & 0xFFFFFF
	b[2] = (posErr&7)<<1 | byte(ilon>>24)
	b[3], b[4], b[5] = byte(ilon>>16), byte(ilon>>8), byte(ilon)
	b[6], b[7], b[8] = byte(ilat>>16), byte(ilat>>8), byte(ilat)
	return b
}

// Talker alias data formats.
const (
	TAFormat7Bit  = 0
	TAFormatISO8  = 1
	TAFormatUTF8  = 2
	TAFormatUTF16 = 3
)

// TalkerAlias accumulates talker alias header and block LCs (FLCO 4..7).
type TalkerAlias struct {
	buf  [28]byte
	have uint8 // bit n set: block n received (0 = header)
}

// Reset discards collected blocks.
func (t *TalkerAlias) Reset() { *t = TalkerAlias{} }

// Add feeds one talker alias LC. It returns the alias decoded from what
// has been received so far and whether it is complete. LCs with other
// FLCOs are ignored.
func (t *TalkerAlias) Add(lc [9]byte) (alias string, complete bool) {
	f := FLCO(lc[0] & 0x3F)
	if f < FLCOTalkerAliasHeader || f > FLCOTalkerAlias3 {
		return t.decode()
	}
	n := int(f - FLCOTalkerAliasHeader)
	if n == 0 && t.have&1 != 0 && t.buf[0] != lc[2] {
		t.Reset() // a different alias started
	}
	copy(t.buf[n*7:], lc[2:9])
	t.have |= 1 << uint(n)
	return t.decode()
}

func (t *TalkerAlias) decode() (string, bool) {
	if t.have&1 == 0 {
		return "", false
	}
	format := t.buf[0] >> 6
	size := int(t.buf[0] >> 1 & 0x1F)
	var need int // bytes of buf needed
	switch format {
	case TAFormat7Bit:
		need = (7 + 7*size + 7) / 8
	case TAFormatUTF16:
		need = 1 + 2*size
	default:
		need = 1 + size
	}
	if need > len(t.buf) {
		need = len(t.buf)
	}
	// number of leading bytes received contiguously
	avail := 0
	for n := 0; n < 4 && t.have&(1<<uint(n)) != 0; n++ {
		avail = (n + 1) * 7
	}
	if avail > need {
		avail = need
	}
	complete := avail >= need

	var sb strings.Builder
	switch format {
	case TAFormat7Bit:
		for i := 0; i < size; i++ {
			pos := 7 + 7*i
			if pos+7 > avail*8 {
				break
			}
			var c byte
			for j := 0; j < 7; j++ {
				c = c<<1 | getBit(t.buf[:], pos+j)
			}
			sb.WriteByte(c)
		}
	case TAFormatISO8:
		for _, c := range t.buf[1:avail] {
			sb.WriteRune(rune(c))
		}
	case TAFormatUTF8:
		s := t.buf[1:avail]
		if !complete {
			// drop a partial multi-byte sequence at the end
			for len(s) > 0 && !utf8.Valid(s) {
				s = s[:len(s)-1]
			}
		}
		sb.Write(s)
	case TAFormatUTF16:
		for i := 1; i+1 < avail; i += 2 {
			sb.WriteRune(rune(uint16(t.buf[i])<<8 | uint16(t.buf[i+1])))
		}
	}
	return strings.TrimRight(sb.String(), "\x00"), complete
}

// EncodeTalkerAlias builds talker alias LCs (header plus blocks as needed)
// for text: 7-bit format if all characters are ASCII, ISO 8859-1 otherwise
// (at most 31 resp. 27 characters; longer text is truncated). Characters
// outside ISO 8859-1 are replaced by '?'.
func EncodeTalkerAlias(text string) [][9]byte {
	var chars []byte
	seven := true
	for _, r := range text {
		switch {
		case r >= 0x20 && r < 0x7F:
			chars = append(chars, byte(r))
		case r >= 0xA0 && r <= 0xFF:
			chars = append(chars, byte(r))
			seven = false
		default:
			chars = append(chars, '?')
		}
	}
	max := 27
	if seven {
		max = 31
	}
	if len(chars) > max {
		chars = chars[:max]
	}
	if len(chars) == 0 {
		return nil
	}
	var buf [28]byte
	pos := 0
	put := func(v uint, n int) {
		for n > 0 {
			n--
			if v>>uint(n)&1 != 0 {
				buf[pos/8] |= 0x80 >> uint(pos%8)
			}
			pos++
		}
	}
	if seven {
		put(TAFormat7Bit, 2)
	} else {
		put(TAFormatISO8, 2)
	}
	put(uint(len(chars)), 5)
	if !seven {
		pos = 8
	}
	for _, c := range chars {
		if seven {
			put(uint(c), 7)
		} else {
			put(uint(c), 8)
		}
	}
	blocks := (pos + 55) / 56
	out := make([][9]byte, blocks)
	for i := range out {
		out[i][0] = byte(FLCOTalkerAliasHeader) + byte(i)
		copy(out[i][2:], buf[i*7:i*7+7])
	}
	return out
}
