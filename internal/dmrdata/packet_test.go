package dmrdata

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"
)

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// Captured payloads with the CRC-32 octets as found in the last data block.
var crc32Vectors = []struct{ name, data, crc string }{
	{"rate12 compressed TMS ack", "d6790062620003bf000700000000000000000000", "210b9a3d"},
	{"rate12 IPv4 LRRP", "45000038fb410000401125490c23380b0d0008fd0fa10fa10024276a0d1a22047fffffff694728710f0a522c2d82534e6c0048564770402b", "82616528"},
	{"defined short data", "0600fb4f3d3f82afc6d80b42ce88668afc7d8b1807e83c308d95bb8be5dd59e95b2837e795af87005ae2a743535ca421601d", "c76ae25c"},
}

func TestCRC32Vectors(t *testing.T) {
	for _, v := range crc32Vectors {
		got := crc32(mustHex(t, v.data))
		var wire [4]byte
		binary.LittleEndian.PutUint32(wire[:], got)
		if hex.EncodeToString(wire[:]) != v.crc {
			t.Errorf("%s: crc32 wire %x, want %s", v.name, wire, v.crc)
		}
	}
}

func TestCRC9Vectors(t *testing.T) {
	// Hytera rate 3/4 confirmed captures (data, serial, crc9, crc32 of last block).
	vecs := []struct {
		data   string
		serial uint8
		crc    uint16
		crc32  string
	}{
		{"47004d00500054002e004a0047004100", 17, 459, ""},
		{"2e00570047005400500044002e004a00", 16, 138, ""},
		{"4a0047005400470050004d0047004a00", 15, 46, ""},
		{"41004a00470044002e004a0041002e00", 14, 63, ""},
		{"4a002e00540047004d00500057005400", 13, 427, ""},
		{"4a002e004d0041005700470044005000", 12, 174, ""},
		{"41004700540050005700470044005400", 11, 60, ""},
		{"2e004a004700570054004d0044002e00", 10, 193, ""},
		{"4a00570041004d004700440050005400", 9, 171, ""},
		{"47004a002e00410047004a0050005400", 8, 199, ""},
		{"540044004a00570041004d0050005400", 7, 251, ""},
		{"50004a002e00540047004a0050004100", 6, 448, ""},
		{"54004400410057004a004d0047005400", 5, 363, ""},
		{"470041002e00540047004a0050004d00", 4, 198, ""},
		{"470041002e005400470054002e004a00", 3, 375, ""},
		{"4100470054002e00410047002e005400", 2, 2, ""},
		{"4a00470044002e00540047004a002e00", 1, 65, ""},
		{"0100000101004d004d00470054002e00", 0, 409, ""},
		{"0001410048004f004a000000", 0, 447, "a197ccb4"},
		{"000000000000000000000000", 2, 312, "f486aed8"},
	}
	for _, v := range vecs {
		d := append(mustHex(t, v.data), mustHex(t, v.crc32)...)
		if got := crc9(d, v.serial, crc9MaskRate34); got != v.crc {
			t.Errorf("crc9(%s, %d) = %d, want %d", v.data, v.serial, got, v.crc)
		}
	}
}

func TestConfirmedBlockWireLayout(t *testing.T) {
	// Captured rate 3/4 confirmed first block: serial 0, CRC-9 MSB first.
	blk := mustHex(t, "00174500002effff00004011f27f0c2337fc")
	p, err := Reassemble(HeaderInfo{DPF: DPFConfirmed}, []Block{{Rate: Rate34, Confirmed: true, Payload: blk}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.FailedBlocks) != 0 {
		t.Fatalf("CRC-9 failed on captured block")
	}
	if p.Serials[0] != 0 {
		t.Fatalf("serial %d", p.Serials[0])
	}
}

func blocksOf(t *testing.T, stream []byte, rate uint8, confirmed bool) []Block {
	t.Helper()
	n := BlockSize(rate)
	if len(stream)%n != 0 {
		t.Fatalf("stream %d not a multiple of %d", len(stream), n)
	}
	var out []Block
	for i := 0; i < len(stream); i += n {
		out = append(out, Block{Rate: rate, Confirmed: confirmed, Payload: stream[i : i+n]})
	}
	return out
}

func TestReassembleCapturedIPv4(t *testing.T) {
	ip := mustHex(t, crc32Vectors[1].data)
	stream := append(append([]byte(nil), ip...), mustHex(t, crc32Vectors[1].crc)...)
	h := HeaderInfo{DPF: DPFUnconfirmed, SAP: SAPIP, Src: 0x23380b, Dst: 0x0008fd, BlocksToFollow: 5}
	p, err := Reassemble(h, blocksOf(t, stream, Rate12, false))
	if err != nil {
		t.Fatal(err)
	}
	if !p.CRCOK || !bytes.Equal(p.Data, ip) {
		t.Fatalf("crcok=%v data=%x", p.CRCOK, p.Data)
	}
	u, err := DecodeUDP(p)
	if err != nil {
		t.Fatal(err)
	}
	if u.SrcIP != [4]byte{12, 35, 56, 11} || u.DstIP != [4]byte{13, 0, 8, 253} || u.SrcPort != PortLRRP || u.DstPort != PortLRRP {
		t.Fatalf("udp %+v", u)
	}
	if IPToID(u.SrcIP) != 0x23380b {
		t.Fatalf("id %d", IPToID(u.SrcIP))
	}
	r, err := ParseLRRP(u.Payload)
	if err != nil || r.Truncated || r.Kind != "triggered" || !r.HasPos {
		t.Fatalf("lrrp %+v err %v", r, err)
	}
	if r.Lat < 49 || r.Lat > 51 || r.Lon < 14 || r.Lon > 16 || r.Alt == nil || r.Heading == nil || r.SpeedKmh == nil {
		t.Fatalf("lrrp values %+v", r)
	}

	// Segmentation reproduces the captured blocks exactly.
	pad, blocks := Segment(ip, Rate12, false)
	if pad != 0 || !bytes.Equal(bytes.Join(blocks, nil), stream) {
		t.Fatalf("segment pad=%d blocks=%x", pad, blocks)
	}

	// A corrupted octet is reported through CRCOK.
	bad := append([]byte(nil), stream...)
	bad[3] ^= 1
	p, err = Reassemble(h, blocksOf(t, bad, Rate12, false))
	if err != nil || p.CRCOK {
		t.Fatalf("corruption not detected: %v %v", p.CRCOK, err)
	}
}

func TestReassembleCompressedTMS(t *testing.T) {
	stream := append(mustHex(t, crc32Vectors[0].data), mustHex(t, crc32Vectors[0].crc)...)
	h := HeaderInfo{DPF: DPFUnconfirmed, SAP: SAPUDPIPComp, Src: 1234, Dst: 5678, PadOctets: 10}
	p, err := Reassemble(h, blocksOf(t, stream, Rate12, false))
	if err != nil || !p.CRCOK {
		t.Fatalf("err %v crc %v", err, p.CRCOK)
	}
	ch, err := ParseCompressedHeader(p.Data)
	if err != nil || ch.ID != 54905 || ch.SPID != 98 || ch.DPID != 98 || ch.SAID != 0 || ch.DAID != 0 {
		t.Fatalf("header %+v %v", ch, err)
	}
	u, err := DecodeUDP(p)
	if err != nil {
		t.Fatal(err)
	}
	if u.SrcIP != RadioIP(1234, 12) || u.DstIP != RadioIP(5678, 12) {
		t.Fatalf("addr %v %v", u.SrcIP, u.DstIP)
	}
	tms, err := ParseTMS(u.Payload)
	if err != nil || tms.Kind != "ack" || tms.Seq != 7 {
		t.Fatalf("tms %+v %v", tms, err)
	}
	if !bytes.Equal(BuildTMSAck(7), u.Payload) {
		t.Fatalf("BuildTMSAck(7) = %x, want %x", BuildTMSAck(7), u.Payload)
	}
}

func TestCompressedExtendedPorts(t *testing.T) {
	b := []byte{0x00, 0x01, 0x01, 0x00, 0x00, 0x0F, 0xA7, 0x0F, 0xA1, 0xAA}
	u, err := ParseCompressedUDP(b, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if u.SrcPort != 4007 || u.DstPort != 4001 || u.DstIP != RadioIP(2, NetServer) || !bytes.Equal(u.Payload, []byte{0xAA}) {
		t.Fatalf("%+v", u)
	}
	if _, err := ParseCompressedUDP(b[:6], 1, 2); err == nil {
		t.Fatal("expected error for truncated extended header")
	}
}

func TestSegmentRoundTrip(t *testing.T) {
	for _, rate := range []uint8{Rate12, Rate34, Rate1} {
		for _, confirmed := range []bool{false, true} {
			for n := 0; n < 300; n += 7 {
				data := make([]byte, n)
				for i := range data {
					data[i] = byte(i*31 + n)
				}
				pad, raw := Segment(data, rate, confirmed)
				dpf := uint8(DPFUnconfirmed)
				if confirmed {
					dpf = DPFConfirmed
				}
				var blocks []Block
				for _, b := range raw {
					if len(b) != BlockSize(rate) {
						t.Fatalf("block size %d", len(b))
					}
					blocks = append(blocks, Block{Rate: rate, Confirmed: confirmed, Payload: b})
				}
				h := HeaderInfo{DPF: dpf, PadOctets: pad, BlocksToFollow: uint8(len(blocks))}
				p, err := Reassemble(h, blocks)
				if err != nil {
					t.Fatalf("rate %d conf %v n %d: %v", rate, confirmed, n, err)
				}
				if !p.CRCOK || len(p.FailedBlocks) != 0 || !bytes.Equal(p.Data, data) {
					t.Fatalf("rate %d conf %v n %d: crc %v failed %v", rate, confirmed, n, p.CRCOK, p.FailedBlocks)
				}
				if confirmed {
					blocks[0].Payload = append([]byte(nil), blocks[0].Payload...)
					blocks[0].Payload[5] ^= 0x80
					p, _ = Reassemble(h, blocks)
					if len(p.FailedBlocks) != 1 || p.FailedBlocks[0] != 0 || p.CRCOK {
						t.Fatalf("corruption not flagged: %v %v", p.FailedBlocks, p.CRCOK)
					}
				}
			}
		}
	}
}

func TestReassembleErrors(t *testing.T) {
	if _, err := Reassemble(HeaderInfo{}, nil); err == nil {
		t.Fatal("no blocks accepted")
	}
	if _, err := Reassemble(HeaderInfo{}, []Block{{Rate: Rate12, Payload: make([]byte, 11)}}); err == nil {
		t.Fatal("short block accepted")
	}
	if _, err := Reassemble(HeaderInfo{}, []Block{{Rate: 7, Payload: make([]byte, 12)}}); err == nil {
		t.Fatal("bad rate accepted")
	}
	if _, err := Reassemble(HeaderInfo{PadOctets: 30}, []Block{{Rate: Rate12, Payload: make([]byte, 12)}}); err == nil {
		t.Fatal("oversized pad accepted")
	}
	if p, b := Segment([]byte{1}, 9, false); p != 0 || b != nil {
		t.Fatal("bad rate segmented")
	}
}

func TestResponseACK(t *testing.T) {
	h := HeaderInfo{DPF: DPFConfirmed, SAP: SAPIP, Src: 100, Dst: 200, SendSeq: 5, ResponseRequested: true, BlocksToFollow: 3}
	r := BuildResponseACK(h)
	if r.DPF != DPFResponse || r.Src != 200 || r.Dst != 100 || r.Class != 0 || r.Type != 1 || r.Status != 5 ||
		r.BlocksToFollow != 0 || r.Group || r.ResponseRequested || !IsResponseACK(r) {
		t.Fatalf("%+v", r)
	}
}

func TestIPv4RoundTrip(t *testing.T) {
	u := UDP{SrcIP: RadioIP(2620001, NetServer), DstIP: RadioIP(2620002, NetRadio), SrcPort: 4005, DstPort: 4005, ID: 77, Payload: BuildARSAck(1)}
	b := BuildIPv4UDP(u)
	if ipChecksum(b[:20]) != 0 {
		t.Fatal("header checksum does not verify")
	}
	got, err := ParseIPv4UDP(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.SrcIP != u.SrcIP || got.DstIP != u.DstIP || got.SrcPort != u.SrcPort || got.DstPort != u.DstPort || got.ID != 77 || !bytes.Equal(got.Payload, u.Payload) {
		t.Fatalf("%+v", got)
	}
	b[10] ^= 1
	if _, err := ParseIPv4UDP(b); err == nil {
		t.Fatal("bad checksum accepted")
	}
	// Trailing pad beyond the IPv4 total length is ignored.
	b[10] ^= 1
	if got, err := ParseIPv4UDP(append(b, 0, 0, 0)); err != nil || !bytes.Equal(got.Payload, u.Payload) {
		t.Fatalf("pad handling: %v", err)
	}
	if RadioIP(0x123456, 12) != [4]byte{12, 0x12, 0x34, 0x56} || IPToID([4]byte{13, 0x12, 0x34, 0x56}) != 0x123456 {
		t.Fatal("radio ip mapping")
	}
}

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }
