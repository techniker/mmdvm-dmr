package dmrdata

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Hytera HDAP service types (first octet, bit 7 = reliable).
const (
	HyteraRCP = 0x02
	HyteraLP  = 0x08
	HyteraTMP = 0x09
	HyteraRRS = 0x11
)

// HDAP is a generic Hytera DMR application protocol frame:
// service(1) opcode(2) length(2) payload checksum(1) 0x03. Opcode and
// length are big-endian except for the radio control protocol (RCP).
type HDAP struct {
	Service    uint8
	Reliable   bool
	Opcode     uint16
	Payload    []byte
	ChecksumOK bool
}

var ErrHDAP = errors.New("dmrdata: malformed Hytera HDAP frame")

func hdapChecksum(b []byte) byte {
	var s byte
	for _, c := range b {
		s += c
	}
	return (s ^ 0xFF) + 0x33
}

func hdapOrder(service uint8) binary.ByteOrder {
	if service&0x7F == HyteraRCP {
		return binary.LittleEndian
	}
	return binary.BigEndian
}

// ParseHDAP parses a Hytera HDAP frame.
func ParseHDAP(b []byte) (HDAP, error) {
	var h HDAP
	if len(b) < 7 {
		return h, ErrHDAP
	}
	h.Service = b[0] & 0x7F
	h.Reliable = b[0]&0x80 != 0
	order := hdapOrder(h.Service)
	h.Opcode = order.Uint16(b[1:3])
	n := int(order.Uint16(b[3:5]))
	if len(b) < 7+n {
		return h, fmt.Errorf("%w: payload length %d, have %d", ErrHDAP, n, len(b)-7)
	}
	if b[6+n] != 0x03 {
		return h, fmt.Errorf("%w: missing end marker", ErrHDAP)
	}
	h.Payload = append([]byte(nil), b[5:5+n]...)
	h.ChecksumOK = hdapChecksum(b[1:5+n]) == b[5+n]
	return h, nil
}

// BuildHDAP serialises an HDAP frame.
func BuildHDAP(h HDAP) []byte {
	s := h.Service & 0x7F
	if h.Reliable {
		s |= 0x80
	}
	out := make([]byte, 5, 7+len(h.Payload))
	out[0] = s
	order := hdapOrder(h.Service)
	order.PutUint16(out[1:3], h.Opcode)
	order.PutUint16(out[3:5], uint16(len(h.Payload)))
	out = append(out, h.Payload...)
	out = append(out, hdapChecksum(out[1:]), 0x03)
	return out
}

// Hytera location protocol opcodes.
const (
	HyteraLPStandardRequest = 0xA001
	HyteraLPStandardReport  = 0xA002
	HyteraLPTriggeredReport = 0xC003
)

// HyteraLocation is a Hytera location protocol report (UDP 3003).
type HyteraLocation struct {
	Opcode    uint16
	RequestID uint32
	RadioIP   [4]byte
	Result    uint16
	Valid     bool // GPS fix valid ('A')
	Lat, Lon  float64
	SpeedKmh  float64
	Heading   float64
	Time      *time.Time
	// Battery is not carried by the location protocol; it stays nil.
	Battery *int
}

// ParseHyteraLocation decodes a standard (0xA002) or triggered (0xC003)
// location report; both carry request ID, radio IP, result and a 40-octet
// NMEA-style GPS block.
func ParseHyteraLocation(b []byte) (HyteraLocation, error) {
	var l HyteraLocation
	h, err := ParseHDAP(b)
	if err != nil {
		return l, err
	}
	if h.Service != HyteraLP {
		return l, fmt.Errorf("%w: service 0x%02x is not location", ErrHDAP, h.Service)
	}
	l.Opcode = h.Opcode
	if h.Opcode != HyteraLPStandardReport && h.Opcode != HyteraLPTriggeredReport {
		return l, fmt.Errorf("%w: location opcode 0x%04x not supported", ErrHDAP, h.Opcode)
	}
	p := h.Payload
	if len(p) < 50 {
		return l, fmt.Errorf("%w: location report needs 50 octets, have %d", ErrHDAP, len(p))
	}
	l.RequestID = binary.BigEndian.Uint32(p[0:4])
	copy(l.RadioIP[:], p[4:8])
	l.Result = binary.BigEndian.Uint16(p[8:10])
	g := p[10:50]
	l.Valid = g[0] == 'A'
	lat, okLat := nmeaDeg(field(g[14:23]), 2)
	lon, okLon := nmeaDeg(field(g[24:34]), 3)
	if g[13] == 'S' {
		lat = -lat
	}
	if g[23] == 'W' {
		lon = -lon
	}
	l.Lat, l.Lon = lat, lon
	if !okLat || !okLon || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		l.Valid = false
	}
	if v, err := parseNumber(field(g[34:37])); err == nil {
		l.SpeedKmh = v * 1.852
	}
	if v, err := parseNumber(field(g[37:40])); err == nil {
		l.Heading = v
	}
	l.Time = nmeaTime(field(g[1:7]), field(g[7:13]))
	return l, nil
}

func field(b []byte) string {
	return strings.TrimSpace(strings.Trim(string(b), "\x00"))
}

// parseNumber is ParseFloat without "NaN" and "Inf", which JSON cannot hold.
func parseNumber(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
		err = strconv.ErrRange
	}
	return v, err
}

// nmeaDeg converts (d)ddmm.mmmm to decimal degrees.
func nmeaDeg(s string, degDigits int) (float64, bool) {
	if len(s) < degDigits+2 {
		return 0, false
	}
	d, err1 := strconv.Atoi(s[:degDigits])
	m, err2 := parseNumber(s[degDigits:])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return float64(d) + m/60, true
}

func nmeaTime(hms, dmy string) *time.Time {
	if len(hms) != 6 || len(dmy) != 6 {
		return nil
	}
	t, err := time.Parse("150405020106", hms+dmy)
	if err != nil {
		return nil
	}
	return &t
}

// BuildHyteraLocationRequest builds a standard immediate location request.
func BuildHyteraLocationRequest(reqID uint32, radio [4]byte) []byte {
	p := make([]byte, 8)
	binary.BigEndian.PutUint32(p[0:4], reqID)
	copy(p[4:8], radio[:])
	return BuildHDAP(HDAP{Service: HyteraLP, Opcode: HyteraLPStandardRequest, Payload: p})
}

// Hytera text message protocol services.
const (
	HyteraTMPPrivate    = 0xA1
	HyteraTMPPrivateAck = 0xA2
	HyteraTMPGroup      = 0xB1
	HyteraTMPGroupAck   = 0xB2
)

// HyteraText is a Hytera text message protocol PDU (UDP 5016).
type HyteraText struct {
	Kind      string // "text" or "ack"
	Service   uint8
	Group     bool
	Confirmed bool // ack requested
	RequestID uint32
	Dst, Src  [4]byte // Src is zero for group acks
	Text      string  // UTF-16LE decoded
	Result    uint8
	Option    []byte
}

// ParseHyteraText decodes private/group text messages and their acks.
func ParseHyteraText(b []byte) (HyteraText, error) {
	var t HyteraText
	h, err := ParseHDAP(b)
	if err != nil {
		return t, err
	}
	if h.Service != HyteraTMP {
		return t, fmt.Errorf("%w: service 0x%02x is not text", ErrHDAP, h.Service)
	}
	flags := byte(h.Opcode >> 8)
	t.Service = byte(h.Opcode)
	t.Confirmed = flags&0x80 != 0
	p := h.Payload
	if flags&0x40 != 0 {
		if len(p) < 2 {
			return t, ErrHDAP
		}
		ol := int(binary.BigEndian.Uint16(p[0:2]))
		if 2+ol > len(p) {
			return t, fmt.Errorf("%w: option overruns payload", ErrHDAP)
		}
		t.Option = append([]byte(nil), p[len(p)-ol:]...)
		p = p[2 : len(p)-ol]
	}
	need := func(n int) error {
		if len(p) < n {
			return fmt.Errorf("%w: text PDU needs %d octets, have %d", ErrHDAP, n, len(p))
		}
		return nil
	}
	switch t.Service {
	case HyteraTMPPrivate, HyteraTMPGroup:
		if err := need(12); err != nil {
			return t, err
		}
		t.Kind = "text"
		t.Group = t.Service == HyteraTMPGroup
		t.RequestID = binary.BigEndian.Uint32(p[0:4])
		copy(t.Dst[:], p[4:8])
		copy(t.Src[:], p[8:12])
		t.Text = decodeUTF16(p[12:], false)
	case HyteraTMPPrivateAck:
		if err := need(13); err != nil {
			return t, err
		}
		t.Kind = "ack"
		t.RequestID = binary.BigEndian.Uint32(p[0:4])
		copy(t.Dst[:], p[4:8])
		copy(t.Src[:], p[8:12])
		t.Result = p[12]
	case HyteraTMPGroupAck:
		if err := need(9); err != nil {
			return t, err
		}
		t.Kind = "ack"
		t.Group = true
		t.RequestID = binary.BigEndian.Uint32(p[0:4])
		copy(t.Dst[:], p[4:8])
		t.Result = p[8]
	default:
		return t, fmt.Errorf("%w: text service 0x%02x not supported", ErrHDAP, t.Service)
	}
	return t, nil
}

// BuildHyteraText builds a private (or group) text message.
func BuildHyteraText(reqID uint32, dst, src [4]byte, text string, group, confirmed bool) []byte {
	svc := uint16(HyteraTMPPrivate)
	if group {
		svc = HyteraTMPGroup
	}
	if confirmed {
		svc |= 0x8000
	}
	p := make([]byte, 12, 12+2*len(text))
	binary.BigEndian.PutUint32(p[0:4], reqID)
	copy(p[4:8], dst[:])
	copy(p[8:12], src[:])
	p = append(p, encodeUTF16(text, false)...)
	return BuildHDAP(HDAP{Service: HyteraTMP, Opcode: svc, Payload: p})
}

// BuildHyteraTextAck acknowledges a private text message.
func BuildHyteraTextAck(reqID uint32, dst, src [4]byte, result uint8) []byte {
	p := make([]byte, 13)
	binary.BigEndian.PutUint32(p[0:4], reqID)
	copy(p[4:8], dst[:])
	copy(p[8:12], src[:])
	p[12] = result
	return BuildHDAP(HDAP{Service: HyteraTMP, Opcode: 0x8000 | HyteraTMPPrivateAck, Payload: p})
}
