package dmrdata

import (
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// A Motorola job ticket as sent by a radio: the first header is followed by
// a proprietary header (DPF 15, MFID 0x10) whose 8 octets start the user
// data: the 5-octet compressed UDP/IP header and the first octets of a TMS
// PDU (captured over the air, OK-DMR discussion 16).
func TestReassembleProprietaryPrefix(t *testing.T) {
	prefix, _ := hex.DecodeString("020144AF930040E0")
	rest, _ := hex.DecodeString("009B043C004A00540053003E000D000A" + "003C00540031003E003C00490031003E" +
		"00540065006D0070006C006100740065" + "00310020004F00720069006E00670000")
	for _, covered := range []bool{false, true} {
		pad := (12 - (len(rest)+4)%12) % 12
		stream := append(append([]byte(nil), rest...), make([]byte, pad)...)
		crcOver := stream
		if covered {
			crcOver = append(append([]byte(nil), prefix...), stream...)
		}
		stream = binary.LittleEndian.AppendUint32(stream, crc32(crcOver))
		var blocks []Block
		for i := 0; i < len(stream); i += 12 {
			blk := make([]byte, 12)
			copy(blk, stream[i:])
			blocks = append(blocks, Block{Rate: Rate12, Payload: blk})
		}
		h := HeaderInfo{DPF: DPFUnconfirmed, SAP: SAPUDPIPComp, Src: 1, Dst: 2, BlocksToFollow: uint8(len(blocks)), PadOctets: uint8(pad), Prefix: prefix}
		p, err := Reassemble(h, blocks)
		if err != nil || !p.CRCOK {
			t.Fatalf("covered=%v: err=%v crcOK=%v", covered, err, p.CRCOK)
		}
		u, err := DecodeUDP(p)
		if err != nil {
			t.Fatal(err)
		}
		m, err := ParseTMS(u.Payload)
		if err != nil || m.Text != "<JTS>\r\n<T1><I1>Template1 Oring" {
			t.Fatalf("covered=%v: tms %q err=%v", covered, m.Text, err)
		}
	}
}
