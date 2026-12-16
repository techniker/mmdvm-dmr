package dmr

// Hamming codes used by BPTC(196,96) and the embedded LC. A code word is
// held in a uint32 with code bit i (as numbered in ETSI / MMDVMHost, data
// bits first, then parity bits) at bit position i. Each code is described
// by the data bit masks of its parity equations; the syndrome to error
// position table is derived from them.

type hammingCode struct {
	n, k   int
	checks []uint32 // per parity bit: mask of data bits it covers
	fix    [32]int8 // syndrome -> bit position to flip (-1: none / uncorrectable)
}

func newHamming(n, k int, eq [][]int) *hammingCode {
	h := &hammingCode{n: n, k: k}
	for _, e := range eq {
		var m uint32
		for _, i := range e {
			m |= 1 << uint(i)
		}
		h.checks = append(h.checks, m)
	}
	for i := range h.fix {
		h.fix[i] = -1
	}
	for i := 0; i < n; i++ {
		h.fix[h.syndrome(1<<uint(i))] = int8(i)
	}
	return h
}

func (h *hammingCode) syndrome(w uint32) int {
	s := 0
	for j, m := range h.checks {
		p := popcount32(w&m) & 1
		if p != int(w>>uint(h.k+j)&1) {
			s |= 1 << uint(j)
		}
	}
	return s
}

func (h *hammingCode) encode(w uint32) uint32 {
	w &= 1<<uint(h.k) - 1
	for j, m := range h.checks {
		w |= uint32(popcount32(w&m)&1) << uint(h.k+j)
	}
	return w
}

// decode corrects a single bit error. It returns the corrected word, the
// syndrome and whether the word is now a valid code word.
func (h *hammingCode) decode(w uint32) (uint32, int, bool) {
	s := h.syndrome(w)
	if s == 0 {
		return w, 0, true
	}
	if p := h.fix[s]; p >= 0 {
		return w ^ 1<<uint(p), s, true
	}
	return w, s, false
}

var (
	// Hamming(15,11,3), BPTC rows.
	hamming15113 = newHamming(15, 11, [][]int{
		{0, 1, 2, 3, 5, 7, 8},
		{1, 2, 3, 4, 6, 8, 9},
		{2, 3, 4, 5, 7, 9, 10},
		{0, 1, 2, 4, 6, 7, 10},
	})
	// Hamming(13,9,3), BPTC columns.
	hamming1393 = newHamming(13, 9, [][]int{
		{0, 1, 3, 5, 6},
		{0, 1, 2, 4, 6, 7},
		{0, 1, 2, 3, 5, 7, 8},
		{0, 2, 4, 5, 8},
	})
	// Hamming(16,11,4), embedded LC rows.
	hamming16114 = newHamming(16, 11, [][]int{
		{0, 1, 2, 3, 5, 7, 8},
		{1, 2, 3, 4, 6, 8, 9},
		{2, 3, 4, 5, 7, 9, 10},
		{0, 1, 2, 4, 6, 7, 10},
		{0, 2, 5, 6, 8, 9, 10},
	})
)

// bitsToWord packs n bits (one per byte) into a word, bit i at position i.
func bitsToWord(b []byte, stride, n int) uint32 {
	var w uint32
	for i := 0; i < n; i++ {
		w |= uint32(b[i*stride]&1) << uint(i)
	}
	return w
}

func wordToBits(w uint32, b []byte, stride, n int) {
	for i := 0; i < n; i++ {
		b[i*stride] = byte(w>>uint(i)) & 1
	}
}
