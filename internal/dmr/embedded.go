package dmr

// Embedded LC: the 72-bit LC plus a 5-bit checksum is placed in an 8x16
// matrix (rows 0-6 Hamming(16,11,4), row 7 column parity), read out in
// columns and sent as four 32-bit fragments in voice bursts B-E.

// embLCPos lists the matrix positions of the 72 LC bits; embCRCPos the
// positions of the 5 checksum bits, MSB first.
var (
	embLCPos  [72]uint8
	embCRCPos = [5]uint8{42, 58, 74, 90, 106}
	// embInterleave[a] is the matrix position sent as raw bit a.
	embInterleave [128]uint8
)

func init() {
	n := 0
	for r := 0; r < 7; r++ {
		w := 10
		if r < 2 {
			w = 11
		}
		for c := 0; c < w; c++ {
			embLCPos[n] = uint8(r*16 + c)
			n++
		}
	}
	b := 0
	for a := 0; a < 128; a++ {
		embInterleave[a] = uint8(b)
		b += 16
		if b > 127 {
			b -= 127
		}
	}
}

// EncodeEmbeddedLC splits a 72-bit LC into the four embedded fragments for
// voice bursts B, C, D, E (LCSS first, continuation, continuation, last).
func EncodeEmbeddedLC(lc [9]byte) [4][4]byte {
	var m [128]byte
	for i, p := range embLCPos {
		m[p] = (lc[i>>3] >> (7 - uint(i&7))) & 1
	}
	crc := crc5(&lc)
	for i, p := range embCRCPos {
		m[p] = (crc >> (4 - uint(i))) & 1
	}
	for r := 0; r < 7; r++ {
		row := m[r*16 : r*16+16]
		wordToBits(hamming16114.encode(bitsToWord(row, 1, 11)), row, 1, 16)
	}
	for c := 0; c < 16; c++ {
		var p byte
		for r := 0; r < 7; r++ {
			p ^= m[r*16+c]
		}
		m[112+c] = p
	}
	var out [4][4]byte
	for a := 0; a < 128; a++ {
		out[a>>5][(a>>3)&3] |= m[embInterleave[a]] << (7 - uint(a&7))
	}
	return out
}

// EmbeddedLCSS returns the LCSS for embedded fragment n (0..3).
func EmbeddedLCSS(n int) uint8 {
	switch n {
	case 0:
		return LCSSFirst
	case 3:
		return LCSSLast
	}
	return LCSSCont
}

// decodeEmbeddedLC reassembles and checks the 128 raw bits.
func decodeEmbeddedLC(raw *[16]byte) ([9]byte, bool) {
	var m [128]byte
	for a := 0; a < 128; a++ {
		m[embInterleave[a]] = (raw[a>>3] >> (7 - uint(a&7))) & 1
	}
	var lc [9]byte
	for r := 0; r < 7; r++ {
		row := m[r*16 : r*16+16]
		w, _, ok := hamming16114.decode(bitsToWord(row, 1, 16))
		if !ok {
			return lc, false
		}
		wordToBits(w, row, 1, 16)
	}
	for c := 0; c < 16; c++ {
		var p byte
		for r := 0; r < 8; r++ {
			p ^= m[r*16+c]
		}
		if p != 0 {
			return lc, false
		}
	}
	for i, p := range embLCPos {
		lc[i>>3] |= m[p] << (7 - uint(i&7))
	}
	var crc uint8
	for _, p := range embCRCPos {
		crc = crc<<1 | m[p]
	}
	return lc, crc == crc5(&lc)
}

// EmbeddedDecoder collects embedded LC fragments of one superframe.
type EmbeddedDecoder struct {
	raw   [16]byte
	state uint8 // number of fragments collected in sequence
}

// Add feeds the fragment of a voice burst with the given LCSS. It returns
// the LC once the last fragment of a complete, valid sequence arrives.
func (d *EmbeddedDecoder) Add(lcss uint8, frag [4]byte) (lc [9]byte, complete bool) {
	switch {
	case lcss == LCSSFirst:
		copy(d.raw[0:4], frag[:])
		d.state = 1
	case lcss == LCSSCont && (d.state == 1 || d.state == 2):
		copy(d.raw[d.state*4:], frag[:])
		d.state++
	case lcss == LCSSLast && d.state == 3:
		copy(d.raw[12:16], frag[:])
		d.state = 0
		return decodeEmbeddedLC(&d.raw)
	default:
		d.state = 0
	}
	return lc, false
}

// Reset discards any partially collected LC.
func (d *EmbeddedDecoder) Reset() { d.state = 0 }
