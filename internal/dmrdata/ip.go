package dmrdata

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Well-known UDP ports.
const (
	PortLRRP      = 4001 // Motorola location
	PortARS       = 4005 // Motorola registration
	PortTMS       = 4007 // Motorola text
	PortHyteraRRS = 3002 // Hytera radio registration
	PortHyteraLP  = 3003 // Hytera location
	PortHyteraTMP = 5016 // Hytera text
	PortETSIText  = 5016 // ETSI UTF-16BE text (compressed port id 1)
	PortETSILIP   = 5017 // ETSI location interface protocol (compressed port id 2)
)

// Radio IP networks (first octet).
const (
	NetRadio  uint8 = 12  // radios (CAI network)
	NetServer uint8 = 13  // hosts behind the radio / dispatch side
	NetGroup  uint8 = 225 // group (multicast) network
)

// UDP is a UDP datagram with its IPv4 addressing.
type UDP struct {
	SrcIP, DstIP     [4]byte
	SrcPort, DstPort uint16
	ID               uint16 // IPv4 identification
	Payload          []byte
}

var (
	ErrNotIPv4    = errors.New("dmrdata: not an IPv4 packet")
	ErrNotUDP     = errors.New("dmrdata: not a UDP packet")
	ErrIPChecksum = errors.New("dmrdata: IPv4 header checksum mismatch")
	ErrIPFragment = errors.New("dmrdata: fragmented IPv4 packet")
)

// ParseIPv4UDP parses an IPv4 packet carrying UDP. The IPv4 header checksum is
// verified; the UDP checksum is ignored.
func ParseIPv4UDP(b []byte) (UDP, error) {
	var u UDP
	if len(b) < 20 || b[0]>>4 != 4 {
		return u, ErrNotIPv4
	}
	ihl := int(b[0]&0xF) * 4
	total := int(binary.BigEndian.Uint16(b[2:4]))
	if ihl < 20 || total < ihl || total > len(b) {
		return u, fmt.Errorf("%w: bad lengths ihl=%d total=%d have=%d", ErrNotIPv4, ihl, total, len(b))
	}
	if ipChecksum(b[:ihl]) != 0 {
		return u, ErrIPChecksum
	}
	if frag := binary.BigEndian.Uint16(b[6:8]); frag&0x3FFF != 0 {
		return u, ErrIPFragment
	}
	if b[9] != 17 {
		return u, ErrNotUDP
	}
	u.ID = binary.BigEndian.Uint16(b[4:6])
	copy(u.SrcIP[:], b[12:16])
	copy(u.DstIP[:], b[16:20])
	seg := b[ihl:total]
	if len(seg) < 8 {
		return u, fmt.Errorf("%w: short UDP header", ErrNotUDP)
	}
	u.SrcPort = binary.BigEndian.Uint16(seg[0:2])
	u.DstPort = binary.BigEndian.Uint16(seg[2:4])
	ulen := int(binary.BigEndian.Uint16(seg[4:6]))
	if ulen < 8 || ulen > len(seg) {
		return u, fmt.Errorf("%w: bad UDP length %d", ErrNotUDP, ulen)
	}
	u.Payload = append([]byte(nil), seg[8:ulen]...)
	return u, nil
}

// BuildIPv4UDP builds an IPv4/UDP packet (TTL 64, no options, UDP checksum 0).
func BuildIPv4UDP(u UDP) []byte {
	total := 28 + len(u.Payload)
	b := make([]byte, total)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(total))
	binary.BigEndian.PutUint16(b[4:6], u.ID)
	b[8] = 64
	b[9] = 17
	copy(b[12:16], u.SrcIP[:])
	copy(b[16:20], u.DstIP[:])
	binary.BigEndian.PutUint16(b[10:12], ipChecksum(b[:20]))
	binary.BigEndian.PutUint16(b[20:22], u.SrcPort)
	binary.BigEndian.PutUint16(b[22:24], u.DstPort)
	binary.BigEndian.PutUint16(b[24:26], uint16(8+len(u.Payload)))
	copy(b[28:], u.Payload)
	return b
}

// CompressedHeader is the ETSI UDP/IPv4 compressed header (TS 102 361-3 §7.2.4).
type CompressedHeader struct {
	ID      uint16 // IPv4 identification
	SAID    uint8  // source IP address identifier (0 radio network, 1 USB/Ethernet)
	DAID    uint8  // destination IP address identifier
	SPID    uint8  // source port identifier (0 = port in extended header)
	DPID    uint8  // destination port identifier
	SrcPort uint16 // resolved port, 0 if the identifier has no known mapping
	DstPort uint16
	HdrLen  int // octets consumed by the header
}

// ParseCompressedHeader decodes the compressed header at the start of b.
func ParseCompressedHeader(b []byte) (CompressedHeader, error) {
	var h CompressedHeader
	if len(b) < 5 {
		return h, fmt.Errorf("%w: compressed header needs 5 octets", ErrShort)
	}
	h.ID = binary.BigEndian.Uint16(b[0:2])
	h.SAID = b[2] >> 4
	h.DAID = b[2] & 0xF
	h.SPID = b[3] & 0x7F
	h.DPID = b[4] & 0x7F
	idx := 5
	ext := func() (uint16, error) {
		if len(b) < idx+2 {
			return 0, fmt.Errorf("%w: missing extended port header", ErrShort)
		}
		v := binary.BigEndian.Uint16(b[idx : idx+2])
		idx += 2
		return v, nil
	}
	var err error
	if h.SPID == 0 {
		if h.SrcPort, err = ext(); err != nil {
			return h, err
		}
	} else {
		h.SrcPort = portFromID(h.SPID)
	}
	if h.DPID == 0 {
		if h.DstPort, err = ext(); err != nil {
			return h, err
		}
	} else {
		h.DstPort = portFromID(h.DPID)
	}
	h.HdrLen = idx
	return h, nil
}

func portFromID(id uint8) uint16 {
	switch id {
	case 1:
		return PortETSIText
	case 2:
		return PortETSILIP
	// Motorola "DMR standard" compression: internal service index + 94.
	case 95:
		return PortLRRP
	case 97:
		return PortARS
	case 98:
		return PortTMS
	case 99:
		return 4008 // telemetry
	}
	return 0
}

func addrFromID(aid uint8, id uint32) [4]byte {
	switch aid {
	case 1:
		return RadioIP(id, NetServer)
	case 2:
		return RadioIP(id, 225) // group network
	}
	return RadioIP(id, NetRadio)
}

// ParseCompressedUDP decodes a SAP 3 packet (ETSI UDP/IPv4 header
// compression). Addresses are rebuilt from the DMR source/destination IDs:
// identifier 0 maps to 12.x.y.z, 1 (USB/Ethernet interface network) to
// 13.x.y.z. Manufacturer-specific port identifiers resolve to port 0; the
// raw identifiers are available through ParseCompressedHeader.
func ParseCompressedUDP(b []byte, src, dst uint32) (UDP, error) {
	h, err := ParseCompressedHeader(b)
	if err != nil {
		return UDP{}, err
	}
	return UDP{
		SrcIP:   addrFromID(h.SAID, src),
		DstIP:   addrFromID(h.DAID, dst),
		SrcPort: h.SrcPort,
		DstPort: h.DstPort,
		ID:      h.ID,
		Payload: append([]byte(nil), b[h.HdrLen:]...),
	}, nil
}

// RadioIP returns net.x.y.z for a 24-bit DMR ID.
func RadioIP(id uint32, net uint8) [4]byte {
	return [4]byte{net, byte(id >> 16), byte(id >> 8), byte(id)}
}

// IPToID returns the 24-bit DMR ID encoded in the low three octets.
func IPToID(ip [4]byte) uint32 {
	return uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}
