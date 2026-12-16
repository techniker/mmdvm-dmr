package dmr

// BPTC(196,96): 13x15 matrix (plus one reserved bit), rows Hamming(15,11,3),
// columns Hamming(13,9,3), interleaved with index a*181 mod 196.

var bptcInterleave [196]uint8

// bptcDataPos lists the matrix positions of the 96 payload bits.
var bptcDataPos [96]uint8

func init() {
	for a := 0; a < 196; a++ {
		bptcInterleave[a] = uint8((a * 181) % 196)
	}
	n := 0
	add := func(from, to int) {
		for a := from; a <= to; a++ {
			bptcDataPos[n] = uint8(a)
			n++
		}
	}
	add(4, 11)
	for r := 1; r < 9; r++ {
		add(r*15+1, r*15+11)
	}
}

// infoBitPos maps the 196 info bits of a data burst to burst bit positions
// (98 bits either side of the slot type / sync field).
func infoBitPos(i int) int {
	if i >= 98 {
		return i + 68
	}
	return i
}

func readInfoBits(b []byte, out *[196]byte) {
	for i := 0; i < 196; i++ {
		out[i] = getBit(b, infoBitPos(i))
	}
}

func writeInfoBits(b []byte, in *[196]byte) {
	for i := 0; i < 196; i++ {
		setBit(b, infoBitPos(i), in[i])
	}
}

// BPTCDecode decodes the 196 info bits of a data burst into 12 bytes,
// correcting errors iteratively. ok is false if b is short or errors remain.
func BPTCDecode(b []byte) (payload [12]byte, ok bool) {
	if !isBurst(b) {
		return payload, false
	}
	var raw, m [196]byte
	readInfoBits(b, &raw)
	for a := 0; a < 196; a++ {
		m[a] = raw[bptcInterleave[a]]
	}

	// Iterative correction as MMDVMHost: columns, then the 9 data rows.
	// If errors remain, continue including the 4 column parity rows (they
	// are Hamming(15,11) code words as well in a product code).
	bptcPasses(&m, 9)
	if ok = bptcConsistent(&m); !ok {
		bptcPasses(&m, 13)
		ok = bptcConsistent(&m)
	}

	for i, p := range bptcDataPos {
		payload[i>>3] |= m[p] << (7 - uint(i&7))
	}
	return payload, ok
}

// bptcPasses runs up to 5 column/row correction passes, checking the first
// rows rows, until a pass finds nothing to fix.
func bptcPasses(m *[196]byte, rows int) {
	for pass := 0; pass < 5; pass++ {
		fixing := false
		for c := 0; c < 15; c++ {
			w := bitsToWord(m[c+1:], 15, 13)
			if nw, s, _ := hamming1393.decode(w); s != 0 && nw != w {
				wordToBits(nw, m[c+1:], 15, 13)
				fixing = true
			}
		}
		for r := 0; r < rows; r++ {
			p := r*15 + 1
			w := bitsToWord(m[p:], 1, 15)
			if nw, s, _ := hamming15113.decode(w); s != 0 && nw != w {
				wordToBits(nw, m[p:], 1, 15)
				fixing = true
			}
		}
		if !fixing {
			return
		}
	}
}

// bptcConsistent reports whether all rows and columns are code words.
func bptcConsistent(m *[196]byte) bool {
	for c := 0; c < 15; c++ {
		if hamming1393.syndrome(bitsToWord(m[c+1:], 15, 13)) != 0 {
			return false
		}
	}
	for r := 0; r < 13; r++ {
		if hamming15113.syndrome(bitsToWord(m[r*15+1:], 1, 15)) != 0 {
			return false
		}
	}
	return true
}

// BPTCEncode encodes 12 bytes into the 196 info bits of b; the slot type
// and sync fields are left untouched.
func BPTCEncode(payload [12]byte, b []byte) {
	if !isBurst(b) {
		return
	}
	var m, raw [196]byte
	for i, p := range bptcDataPos {
		m[p] = (payload[i>>3] >> (7 - uint(i&7))) & 1
	}
	for r := 0; r < 9; r++ {
		p := r*15 + 1
		wordToBits(hamming15113.encode(bitsToWord(m[p:], 1, 11)), m[p:], 1, 15)
	}
	for c := 0; c < 15; c++ {
		wordToBits(hamming1393.encode(bitsToWord(m[c+1:], 15, 9)), m[c+1:], 15, 13)
	}
	for a := 0; a < 196; a++ {
		raw[bptcInterleave[a]] = m[a]
	}
	writeInfoBits(b, &raw)
}
