package engine

import (
	"bytes"
	"math/bits"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
)

// Bit-level combining of repeated confirmed data packets.
//
// A radio repeats an unanswered confirmed packet bit for bit. On a marginal
// link each attempt has a few bit errors per block, too many for the rate
// 3/4 trellis code, but rarely at the same positions. Where two receptions
// of a block differ, one of them is wrong; trying the combinations of those
// bits, or a majority vote over three or more receptions, usually restores
// the block. A candidate must pass the block's CRC-9 with the right serial
// number, and the packet's CRC-32 decides between candidates, so a
// combination can never deliver wrong data.

const (
	combineMaxDiff  = 9   // differing bits searched exhaustively per pair (2^9 decodes)
	combineMaxCands = 8   // CRC-9-valid candidates kept per block
	combineMaxTries = 512 // block combinations checked against the CRC-32
	combineMaxRaw   = 4   // receptions kept per block position
)

// rawBlock is one received data burst.
type rawBlock struct {
	dt   dmr.DataType
	data [33]byte
}

func decodeDataBurst(dt dmr.DataType, data []byte) (dmrdata.Block, bool) {
	switch dt {
	case dmr.DTRate34:
		p, ok := dmr.DecodeRate34(data)
		return dmrdata.Block{Rate: dmrdata.Rate34, Confirmed: true, Payload: p[:]}, ok
	case dmr.DTRate12:
		p, ok := dmr.DecodeRate12(data)
		return dmrdata.Block{Rate: dmrdata.Rate12, Confirmed: true, Payload: p[:]}, ok
	case dmr.DTRate1:
		p, ok := dmr.DecodeRate1(data)
		return dmrdata.Block{Rate: dmrdata.Rate1, Confirmed: true, Payload: p[:]}, ok
	}
	return dmrdata.Block{}, false
}

func getBurstBit(b []byte, i int) byte { return b[i>>3] >> (7 - uint(i&7)) & 1 }

func flipBurstBit(b []byte, i int) { b[i>>3] ^= 1 << (7 - uint(i&7)) }

// blockCandidates returns decodes of the block at position serial, built
// from its receptions, that pass the CRC-9. Receptions of other burst
// types (a different rate) are ignored.
func blockCandidates(serial uint8, recs []rawBlock) []dmrdata.Block {
	if len(recs) < 2 {
		return nil
	}
	dt := recs[0].dt
	var same []rawBlock
	for _, r := range recs {
		if r.dt == dt {
			same = append(same, r)
		}
	}
	var out []dmrdata.Block
	try := func(data []byte) bool {
		blk, ok := decodeDataBurst(dt, data)
		if !ok {
			return false
		}
		if sn, good := dmrdata.ConfirmedBlockOK(blk); !good || sn != serial {
			return false
		}
		for _, c := range out {
			if bytes.Equal(c.Payload, blk.Payload) {
				return false
			}
		}
		out = append(out, blk)
		return len(out) >= combineMaxCands
	}

	// Majority vote over three or more receptions.
	if len(same) >= 3 {
		v := same[0].data
		for i := 0; i < dmr.InfoBits; i++ {
			pos := dmr.InfoBitPos(i)
			ones := 0
			for _, r := range same {
				ones += int(getBurstBit(r.data[:], pos))
			}
			if (getBurstBit(v[:], pos) == 1) != (ones*2 > len(same)) {
				flipBurstBit(v[:], pos)
			}
		}
		if try(v[:]) {
			return out
		}
	}

	// Every combination of the differing bits of each pair of receptions.
	for a := 0; a < len(same); a++ {
		for b := a + 1; b < len(same); b++ {
			var diff []int
			for i := 0; i < dmr.InfoBits; i++ {
				pos := dmr.InfoBitPos(i)
				if getBurstBit(same[a].data[:], pos) != getBurstBit(same[b].data[:], pos) {
					diff = append(diff, pos)
					if len(diff) > combineMaxDiff {
						break
					}
				}
			}
			if len(diff) == 0 || len(diff) > combineMaxDiff {
				continue
			}
			// Fewer flips first: the receptions are more often right than wrong.
			n := uint(len(diff))
			for k := 1; k < int(n); k++ {
				for mask := uint32(1); mask < 1<<n-1; mask++ {
					if bits.OnesCount32(mask) != k {
						continue
					}
					v := same[a].data
					for j := uint(0); j < n; j++ {
						if mask>>j&1 == 1 {
							flipBurstBit(v[:], diff[j])
						}
					}
					if try(v[:]) {
						return out
					}
				}
			}
		}
	}
	return out
}

// combineBlocks tries to repair the failed positions of blocks from their
// receptions. It returns the packet and the number of repaired blocks.
func combineBlocks(info dmrdata.HeaderInfo, blocks []dmrdata.Block, failed []int, recs map[int][]rawBlock) (dmrdata.Packet, int, bool) {
	cands := make([][]dmrdata.Block, len(failed))
	for i, pos := range failed {
		cands[i] = blockCandidates(uint8(pos), recs[pos])
		if len(cands[i]) == 0 {
			return dmrdata.Packet{}, 0, false
		}
	}
	work := append([]dmrdata.Block(nil), blocks...)
	idx := make([]int, len(failed))
	for tries := 0; tries < combineMaxTries; tries++ {
		for i, pos := range failed {
			work[pos] = cands[i][idx[i]]
		}
		if p, err := dmrdata.Reassemble(info, work); err == nil && p.CRCOK && len(p.FailedBlocks) == 0 {
			return p, len(failed), true
		}
		// next combination
		i := 0
		for ; i < len(idx); i++ {
			idx[i]++
			if idx[i] < len(cands[i]) {
				break
			}
			idx[i] = 0
		}
		if i == len(idx) {
			break
		}
	}
	return dmrdata.Packet{}, 0, false
}

// receptionDiffs returns, for each pair of receptions, the number of info
// bits in which they differ.
func receptionDiffs(recs []rawBlock) []int {
	var out []int
	for a := 0; a < len(recs); a++ {
		for b := a + 1; b < len(recs); b++ {
			n := 0
			for i := 0; i < dmr.InfoBits; i++ {
				pos := dmr.InfoBitPos(i)
				if getBurstBit(recs[a].data[:], pos) != getBurstBit(recs[b].data[:], pos) {
					n++
				}
			}
			out = append(out, n)
		}
	}
	return out
}
