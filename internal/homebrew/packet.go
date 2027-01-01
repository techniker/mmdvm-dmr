// Package homebrew implements the MMDVM "Homebrew" repeater protocol
// (DMRD voice/data packets, RPTL/RPTK/RPTC login, RPTPING keep-alive),
// both as a peer (hotspot side) and as a master (hub side).
package homebrew

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

// Frame types encoded in DMRD byte 15 bits 5..4.
const (
	FrameVoice     = 0
	FrameVoiceSync = 1
	FrameDataSync  = 2
)

// Packet is a decoded DMRD packet.
type Packet struct {
	Seq       uint8
	Src, Dst  uint32
	PeerID    uint32
	Slot      uint8 // 1 or 2
	Private   bool  // FLCO user-user
	FrameType uint8 // FrameVoice / FrameVoiceSync / FrameDataSync
	DTypeVSeq uint8 // data type (data sync) or voice sequence 0..5
	StreamID  uint32
	Burst     [33]byte
	BER       uint8
	RSSI      uint8
}

// DMRDLen is the packet length with BER and RSSI trailer.
const DMRDLen = 55

// Marshal encodes the packet as DMRD (55 bytes).
func (p *Packet) Marshal() []byte {
	b := make([]byte, DMRDLen)
	copy(b, "DMRD")
	b[4] = p.Seq
	put24(b[5:], p.Src)
	put24(b[8:], p.Dst)
	binary.BigEndian.PutUint32(b[11:], p.PeerID)
	var f byte
	if p.Slot == 2 {
		f |= 0x80
	}
	if p.Private {
		f |= 0x40
	}
	f |= (p.FrameType & 3) << 4
	f |= p.DTypeVSeq & 0x0F
	b[15] = f
	binary.BigEndian.PutUint32(b[16:], p.StreamID)
	copy(b[20:53], p.Burst[:])
	b[53] = p.BER
	b[54] = p.RSSI
	return b
}

// Unmarshal decodes a DMRD packet (53 or 55 bytes).
func Unmarshal(b []byte) (Packet, error) {
	var p Packet
	if len(b) < 53 || string(b[:4]) != "DMRD" {
		return p, errors.New("not a DMRD packet")
	}
	p.Seq = b[4]
	p.Src = get24(b[5:])
	p.Dst = get24(b[8:])
	p.PeerID = binary.BigEndian.Uint32(b[11:])
	f := b[15]
	p.Slot = 1
	if f&0x80 != 0 {
		p.Slot = 2
	}
	p.Private = f&0x40 != 0
	p.FrameType = (f >> 4) & 3
	p.DTypeVSeq = f & 0x0F
	p.StreamID = binary.BigEndian.Uint32(b[16:])
	copy(p.Burst[:], b[20:53])
	if len(b) >= 55 {
		p.BER, p.RSSI = b[53], b[54]
	}
	return p, nil
}

func put24(b []byte, v uint32) { b[0], b[1], b[2] = byte(v>>16), byte(v>>8), byte(v) }
func get24(b []byte) uint32    { return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]) }

// PeerConfig is the RPTC configuration block a peer announces.
type PeerConfig struct {
	Callsign    string
	RXFreq      uint32
	TXFreq      uint32
	Power       uint8
	ColorCode   uint8
	Latitude    float64
	Longitude   float64
	Height      int
	Location    string
	Description string
	Slots       byte // '1','2','3' duplex both,'4' simplex
	URL         string
	SoftwareID  string
	PackageID   string
}

func pad(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s + strings.Repeat(" ", n-len(s))
}

// MarshalRPTC builds the 302-byte RPTC packet.
func (c PeerConfig) MarshalRPTC(id uint32) []byte {
	slots := c.Slots
	if slots == 0 {
		slots = '4'
	}
	s := fmt.Sprintf("%s%09d%09d%02d%02d%s%s%03d%s%s%c%s%s%s",
		pad(c.Callsign, 8), c.RXFreq, c.TXFreq, min(int(c.Power), 99), c.ColorCode,
		pad(fmt.Sprintf("%08.4f", c.Latitude), 8), pad(fmt.Sprintf("%09.4f", c.Longitude), 9),
		max(0, min(c.Height, 999)), pad(c.Location, 20), pad(c.Description, 19), slots,
		pad(c.URL, 124), pad(c.SoftwareID, 40), pad(c.PackageID, 40))
	b := make([]byte, 8, 302)
	copy(b, "RPTC")
	binary.BigEndian.PutUint32(b[4:], id)
	b = append(b, s...)
	return b[:302]
}

// ParseRPTC parses an RPTC packet leniently.
func ParseRPTC(b []byte) (uint32, PeerConfig, error) {
	var c PeerConfig
	if len(b) < 302 || string(b[:4]) != "RPTC" {
		return 0, c, errors.New("bad RPTC")
	}
	id := binary.BigEndian.Uint32(b[4:])
	f := string(b[8:302])
	field := func(off, n int) string { return strings.TrimSpace(f[off : off+n]) }
	var u uint64
	c.Callsign = field(0, 8)
	fmt.Sscan(field(8, 9), &u)
	c.RXFreq = uint32(u)
	fmt.Sscan(field(17, 9), &u)
	c.TXFreq = uint32(u)
	var n int
	fmt.Sscan(field(26, 2), &n)
	c.Power = uint8(n)
	fmt.Sscan(field(28, 2), &n)
	c.ColorCode = uint8(n)
	fmt.Sscan(field(30, 8), &c.Latitude)
	fmt.Sscan(field(38, 9), &c.Longitude)
	if !(math.Abs(c.Latitude) <= 90 && math.Abs(c.Longitude) <= 180) { // also NaN
		c.Latitude, c.Longitude = 0, 0
	}
	fmt.Sscan(field(47, 3), &c.Height)
	c.Location = field(50, 20)
	c.Description = field(70, 19)
	c.Slots = f[89]
	c.URL = field(90, 124)
	c.SoftwareID = field(214, 40)
	c.PackageID = field(254, 40)
	return id, c, nil
}
