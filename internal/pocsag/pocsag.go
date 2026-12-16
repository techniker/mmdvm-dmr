// Package pocsag encodes POCSAG pages (512/1200 bit/s paging) for the
// MMDVM POCSAG transmitter: batches of a sync codeword and 8 frames of two
// 32-bit codewords. The modem sends the preamble itself.
//
// Codeword: bit 31 flag (0 address, 1 message), 20 data bits, 10 BCH(31,21)
// check bits, even parity. An address codeword carries RIC>>3 (18 bits)
// and the 2 function bits and sits in frame RIC&7; message codewords follow
// it directly, across frames and batches.
package pocsag

import (
	"errors"
	"strings"
)

const (
	SyncWord = 0x7CD215D8
	IdleWord = 0x7A89C197
	bchPoly  = 0x769 // x^10 + x^9 + x^8 + x^6 + x^5 + x^3 + 1

	// BatchBytes is one batch as sent to the modem.
	BatchBytes = 17 * 4
	MaxRIC     = 1<<21 - 1
)

// Kind of page.
type Kind string

const (
	Numeric Kind = "numeric"
	Alpha   Kind = "alpha"
	Tone    Kind = "tone" // address only; the function bits select the tone
)

// Page is one message to one pager address.
type Page struct {
	RIC      uint32
	Function uint8 // 0..3; numeric usually 0, alphanumeric 3
	Kind     Kind
	Text     string
}

// codeword completes 21 data bits (flag + 20) with BCH check and parity.
func codeword(data21 uint32) uint32 {
	cw := (data21 & 0x1FFFFF) << 10
	rem := cw
	for bit := 30; bit >= 10; bit-- {
		if rem&(1<<uint(bit)) != 0 {
			rem ^= bchPoly << uint(bit-10)
		}
	}
	cw = (cw | rem) << 1
	p := uint32(0)
	for v := cw; v != 0; v &= v - 1 {
		p ^= 1
	}
	return cw | p
}

// Valid checks a codeword's BCH check bits and parity.
func Valid(cw uint32) bool { return codeword(cw>>11) == cw }

var numericChars = map[rune]uint32{'0': 0, '1': 1, '2': 2, '3': 3, '4': 4, '5': 5, '6': 6, '7': 7, '8': 8, '9': 9,
	'*': 0xA, 'U': 0xB, 'u': 0xB, ' ': 0xC, '-': 0xD, ')': 0xE, ']': 0xE, '(': 0xF, '[': 0xF}

func rev4(v uint32) uint32 { return (v&1)<<3 | (v&2)<<1 | (v&4)>>1 | (v&8)>>3 }

// messageWords returns the message codewords of a page.
func messageWords(p Page) ([]uint32, error) {
	var bits []byte
	switch p.Kind {
	case Tone:
		return nil, nil
	case Numeric:
		for _, r := range p.Text {
			v, ok := numericChars[r]
			if !ok {
				return nil, errors.New("numeric pages allow 0-9, space, *, U, -, ( and )")
			}
			v = rev4(v)
			for i := 3; i >= 0; i-- {
				bits = append(bits, byte(v>>uint(i))&1)
			}
		}
		for len(bits)%20 != 0 { // pad with spaces
			v := rev4(0xC)
			for i := 3; i >= 0 && len(bits)%20 != 0; i-- {
				bits = append(bits, byte(v>>uint(i))&1)
			}
		}
	case Alpha:
		for _, r := range p.Text {
			if r < 0x20 || r > 0x7E {
				r = '?'
			}
			for i := 0; i < 7; i++ { // 7-bit ASCII, least significant bit first
				bits = append(bits, byte(r>>uint(i))&1)
			}
		}
		for len(bits)%20 != 0 {
			bits = append(bits, 0)
		}
	default:
		return nil, errors.New("unknown page type")
	}
	var out []uint32
	for i := 0; i < len(bits); i += 20 {
		v := uint32(1) << 20 // message flag
		for j := 0; j < 20; j++ {
			v |= uint32(bits[i+j]) << uint(19-j)
		}
		out = append(out, codeword(v))
	}
	return out, nil
}

// Encode returns the batches (68 bytes each, big endian) for the pages,
// sent back to back.
func Encode(pages []Page) ([][BatchBytes]byte, error) {
	var stream []uint32 // codewords after the sync words, 16 per batch
	for _, p := range pages {
		if p.RIC > MaxRIC {
			return nil, errors.New("pager address (RIC) must be 0..2097151")
		}
		if p.Function > 3 {
			return nil, errors.New("function must be 0..3")
		}
		if p.Kind != Tone && strings.TrimSpace(p.Text) == "" {
			return nil, errors.New("empty message")
		}
		msg, err := messageWords(p)
		if err != nil {
			return nil, err
		}
		// Idle until the frame of this address (two codewords per frame).
		frame := int(p.RIC & 7)
		for len(stream)%16 != frame*2 {
			stream = append(stream, IdleWord)
		}
		stream = append(stream, codeword((p.RIC>>3)<<2|uint32(p.Function)))
		stream = append(stream, msg...)
		stream = append(stream, IdleWord) // ends the message
	}
	for len(stream)%16 != 0 {
		stream = append(stream, IdleWord)
	}
	out := make([][BatchBytes]byte, len(stream)/16)
	for b := range out {
		put := func(i int, v uint32) {
			out[b][i*4], out[b][i*4+1], out[b][i*4+2], out[b][i*4+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
		}
		put(0, SyncWord)
		for i := 0; i < 16; i++ {
			put(i+1, stream[b*16+i])
		}
	}
	return out, nil
}
