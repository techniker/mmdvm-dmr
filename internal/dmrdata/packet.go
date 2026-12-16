// Package dmrdata implements DMR layer 3 packet data: reassembly and
// segmentation of data blocks (ETSI TS 102 361-1 §9.2 / Annex B), IPv4/UDP
// handling (TS 102 361-3) and the common vendor application protocols
// (Motorola ARS/TMS/LRRP, Hytera location and text messages).
//
// The package works on FEC-decoded block payloads and never touches bursts.
package dmrdata

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Data packet formats (DPF) of the data header.
const (
	DPFUDT          = 0x0
	DPFResponse     = 0x1
	DPFUnconfirmed  = 0x2
	DPFConfirmed    = 0x3
	DPFDefinedShort = 0xD
	DPFRawShort     = 0xE
	DPFProprietary  = 0xF
)

// Service access points (SAP) of the data header.
const (
	SAPUDT         = 0x0
	SAPTCPIPComp   = 0x2
	SAPUDPIPComp   = 0x3
	SAPIP          = 0x4
	SAPARP         = 0x5
	SAPProprietary = 0x9
	SAPShortData   = 0xA
)

// Block rates, as used in Block.Rate and Segment.
const (
	Rate12 uint8 = 12 // rate 1/2, 12 octets per block
	Rate34 uint8 = 34 // rate 3/4, 18 octets per block
	Rate1  uint8 = 1  // rate 1, 24 octets per block
)

// Response packet class/type values (ETSI TS 102 361-1 response packet header).
const (
	RespClassACK   = 0x0
	RespClassNACK  = 0x1
	RespClassSACK  = 0x2
	RespTypeACKAll = 0x1
)

// HeaderInfo carries the data header fields this package needs. It is
// filled by the burst layer from the decoded data header and, for outgoing
// packets, converted back by it.
type HeaderInfo struct {
	DPF               uint8
	SAP               uint8
	Group             bool
	ResponseRequested bool
	Src, Dst          uint32
	BlocksToFollow    uint8
	PadOctets         uint8
	FullMessage       bool
	ReSync            bool
	SendSeq           uint8 // N(S), 3 bits
	FSN               uint8 // fragment sequence number, 4 bits
	// Response header fields.
	Class  uint8
	Type   uint8
	Status uint8
	// Prefix holds the user data carried in a proprietary header (DPF 15)
	// that followed this header: its 8 manufacturer-specific octets come
	// before the data blocks. Motorola sends e.g. job tickets this way.
	Prefix []byte
}

// Block is one FEC-decoded data block payload.
type Block struct {
	Rate      uint8 // Rate12, Rate34 or Rate1
	Confirmed bool
	Payload   []byte // 12, 18 or 24 octets
}

// Packet is a reassembled data packet.
type Packet struct {
	Src, Dst     uint32
	Group        bool
	SAP          uint8
	Confirmed    bool
	Data         []byte // user data with pad octets and CRC-32 removed
	CRCOK        bool   // CRC-32 over user data and pad matched
	FailedBlocks []int  // indices of confirmed blocks whose CRC-9 failed
	Serials      []uint8
	Prefix       []byte // octets from a proprietary header, already at the start of Data
}

var (
	ErrNoBlocks  = errors.New("dmrdata: no data blocks")
	ErrBlockSize = errors.New("dmrdata: block payload size does not match rate")
	ErrShort     = errors.New("dmrdata: packet too short")
	ErrBadRate   = errors.New("dmrdata: unknown block rate")
)

// BlockSize returns the payload size in octets of one block of the rate.
func BlockSize(rate uint8) int {
	switch rate {
	case Rate12:
		return 12
	case Rate34:
		return 18
	case Rate1:
		return 24
	}
	return 0
}

// BlockCapacity returns the user octets one block carries.
func BlockCapacity(rate uint8, confirmed bool) int {
	n := BlockSize(rate)
	if n > 0 && confirmed {
		n -= 2
	}
	return n
}

func crc9Mask(rate uint8) uint16 {
	switch rate {
	case Rate34:
		return crc9MaskRate34
	case Rate1:
		return crc9MaskRate1
	}
	return crc9MaskRate12
}

// Reassemble joins the data blocks of one packet. Confirmed blocks are
// recognised from the header DPF or the block flag; their 7-bit serial and
// CRC-9 are stripped and checked. Blocks are taken in the given order.
// The final four octets carry the CRC-32 over user data plus pad octets.
// A CRC failure is reported through CRCOK/FailedBlocks, not as an error.
func Reassemble(h HeaderInfo, blocks []Block) (Packet, error) {
	p := Packet{Src: h.Src, Dst: h.Dst, Group: h.Group, SAP: h.SAP, Prefix: h.Prefix}
	if len(blocks) == 0 {
		return p, ErrNoBlocks
	}
	confirmed := h.DPF == DPFConfirmed
	for _, b := range blocks {
		if b.Confirmed {
			confirmed = true
		}
	}
	p.Confirmed = confirmed

	var stream []byte
	for i, b := range blocks {
		size := BlockSize(b.Rate)
		if size == 0 {
			return p, ErrBadRate
		}
		if len(b.Payload) != size {
			return p, fmt.Errorf("%w: block %d has %d octets, rate %d needs %d",
				ErrBlockSize, i, len(b.Payload), b.Rate, size)
		}
		if confirmed {
			serial := b.Payload[0] >> 1
			want := uint16(b.Payload[0]&1)<<8 | uint16(b.Payload[1])
			if crc9(b.Payload[2:], serial, crc9Mask(b.Rate)) != want {
				p.FailedBlocks = append(p.FailedBlocks, i)
			}
			p.Serials = append(p.Serials, serial)
			stream = append(stream, b.Payload[2:]...)
		} else {
			stream = append(stream, b.Payload...)
		}
	}
	if len(stream) < 4 {
		return p, ErrShort
	}
	body := stream[:len(stream)-4]
	got := binary.LittleEndian.Uint32(stream[len(stream)-4:])
	p.CRCOK = crc32(body) == got
	if len(h.Prefix) > 0 {
		// Whether the packet CRC covers the proprietary header octets is
		// not documented: accept either.
		withPrefix := append(append([]byte(nil), h.Prefix...), body...)
		if !p.CRCOK {
			p.CRCOK = crc32(withPrefix) == got
		}
		body = withPrefix
	}
	pad := int(h.PadOctets)
	if pad > len(body) {
		return p, fmt.Errorf("%w: %d pad octets exceed %d octets", ErrShort, pad, len(body))
	}
	p.Data = append([]byte(nil), body[:len(body)-pad]...)
	return p, nil
}

// Segment splits user data into data block payloads of the given rate,
// appending pad octets and the CRC-32 and, for confirmed delivery, the
// serial number and CRC-9 of every block. Serial numbers start at 0.
// It returns nil blocks for an unknown rate.
func Segment(data []byte, rate uint8, confirmed bool) (padOctets uint8, blocks [][]byte) {
	capacity := BlockCapacity(rate, confirmed)
	if capacity <= 0 {
		return 0, nil
	}
	n := (len(data) + 4 + capacity - 1) / capacity
	if n == 0 {
		n = 1
	}
	total := n * capacity
	pad := total - len(data) - 4
	body := make([]byte, total)
	copy(body, data)
	binary.LittleEndian.PutUint32(body[total-4:], crc32(body[:total-4]))

	mask := crc9Mask(rate)
	for i := 0; i < n; i++ {
		chunk := body[i*capacity : (i+1)*capacity]
		if !confirmed {
			blocks = append(blocks, append([]byte(nil), chunk...))
			continue
		}
		serial := uint8(i & 0x7F)
		c := crc9(chunk, serial, mask)
		blk := make([]byte, 0, capacity+2)
		blk = append(blk, serial<<1|byte(c>>8), byte(c))
		blk = append(blk, chunk...)
		blocks = append(blocks, blk)
	}
	return uint8(pad), blocks
}

// BuildResponseACK returns the response header acknowledging a confirmed
// packet completely ("ACK, all blocks received"): DPF response, addresses
// swapped, individual, no blocks to follow, status = N(S) of the packet.
func BuildResponseACK(h HeaderInfo) HeaderInfo {
	return HeaderInfo{
		DPF:    DPFResponse,
		SAP:    h.SAP,
		Src:    h.Dst,
		Dst:    h.Src,
		Class:  RespClassACK,
		Type:   RespTypeACKAll,
		Status: h.SendSeq & 0x7,
	}
}

// IsResponseACK reports whether a response header acknowledges all blocks.
func IsResponseACK(h HeaderInfo) bool {
	return h.DPF == DPFResponse && h.Class == RespClassACK && h.Type == RespTypeACKAll
}

// DecodeUDP extracts the UDP datagram carried by a reassembled packet:
// SAP 4 carries a full IPv4 packet, SAP 3 the ETSI compressed UDP/IPv4 header.
func DecodeUDP(p Packet) (UDP, error) {
	switch p.SAP {
	case SAPIP:
		return ParseIPv4UDP(p.Data)
	case SAPUDPIPComp:
		return ParseCompressedUDP(p.Data, p.Src, p.Dst)
	}
	return UDP{}, fmt.Errorf("dmrdata: SAP %d does not carry UDP", p.SAP)
}

// ConfirmedBlockOK checks the CRC-9 of a confirmed data block and returns
// its serial number (the block's position in the packet).
func ConfirmedBlockOK(b Block) (serial uint8, ok bool) {
	size := BlockSize(b.Rate)
	if size == 0 || len(b.Payload) != size {
		return 0, false
	}
	serial = b.Payload[0] >> 1
	want := uint16(b.Payload[0]&1)<<8 | uint16(b.Payload[1])
	return serial, crc9(b.Payload[2:], serial, crc9Mask(b.Rate)) == want
}
