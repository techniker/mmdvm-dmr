package dmrdata

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// ARS PDU types (first header, low nibble).
const (
	ARSDeviceRegistration   = 0x0
	ARSDeviceDeregistration = 0x1
	ARSQuery                = 0x4
	ARSUserRegistration     = 0x5
	ARSUserDeregistration   = 0x6
	ARSUserResponse         = 0x7
	ARSResponse             = 0xF
)

// ARS is a Motorola Automatic Registration Service PDU (UDP 4005).
type ARS struct {
	// Kind is "register", "deregister", "query", "ack", "user_register",
	// "user_deregister" or "user_response".
	Kind string
	Type uint8 // PDU type nibble
	// First header flags.
	MoreHeaders  bool
	Acknowledged bool // requests: ack wanted; responses: set means failure
	Priority     bool
	Control      bool
	Event        uint8  // registration event: 1 initial, 2 refresh (0 if absent)
	Encoding     uint8  // registration encoding (0 = UTF-8)
	ID           string // device identifier (radio ID as decimal text)
	User         string
	Password     string
	// Response second header: refresh time in 30 min units on success,
	// failure reason on failure. Valid when HasSecond is set.
	HasSecond bool
	Second    uint8
	Raw       []byte
}

var ErrARS = errors.New("dmrdata: malformed ARS PDU")

// ParseARS parses an ARS PDU including its 2-octet length prefix.
func ParseARS(b []byte) (ARS, error) {
	a := ARS{Raw: append([]byte(nil), b...)}
	if len(b) < 3 {
		return a, ErrARS
	}
	n := int(binary.BigEndian.Uint16(b[0:2]))
	if n < 1 || len(b) < 2+n {
		return a, fmt.Errorf("%w: length %d, have %d", ErrARS, n, len(b)-2)
	}
	m := b[2 : 2+n]
	h := m[0]
	a.MoreHeaders = h&0x80 != 0
	a.Acknowledged = h&0x40 != 0
	a.Priority = h&0x20 != 0
	a.Control = h&0x10 != 0
	a.Type = h & 0xF
	idx := 1
	switch a.Type {
	case ARSDeviceRegistration, ARSUserRegistration:
		if a.Type == ARSDeviceRegistration {
			a.Kind = "register"
		} else {
			a.Kind = "user_register"
		}
		if a.MoreHeaders {
			if idx >= len(m) {
				return a, ErrARS
			}
			a.Event = (m[idx] >> 5) & 0x3
			a.Encoding = m[idx] & 0x1F
			idx++
		}
		var fields [3]string
		for i := range fields {
			if idx >= len(m) {
				if i == 0 {
					return a, fmt.Errorf("%w: missing device identifier", ErrARS)
				}
				break
			}
			l := int(m[idx])
			idx++
			if idx+l > len(m) {
				return a, fmt.Errorf("%w: field overruns PDU", ErrARS)
			}
			fields[i] = string(m[idx : idx+l])
			idx += l
		}
		a.ID, a.User, a.Password = fields[0], fields[1], fields[2]
	case ARSDeviceDeregistration:
		a.Kind = "deregister"
	case ARSUserDeregistration:
		a.Kind = "user_deregister"
	case ARSQuery:
		a.Kind = "query"
	case ARSUserResponse:
		a.Kind = "user_response"
		if a.MoreHeaders && idx < len(m) {
			a.HasSecond, a.Second = true, m[idx]&0x7F
		}
	case ARSResponse:
		a.Kind = "ack"
		if a.MoreHeaders && idx < len(m) {
			a.HasSecond, a.Second = true, m[idx]&0x7F
		}
	default:
		return a, fmt.Errorf("%w: unknown PDU type %d", ErrARS, a.Type)
	}
	return a, nil
}

func lenPrefixed(m []byte) []byte {
	out := make([]byte, 2, 2+len(m))
	binary.BigEndian.PutUint16(out, uint16(len(m)))
	return append(out, m...)
}

// BuildARSAck builds the server's positive registration acknowledgement.
// refresh is the re-registration interval in 30 minute units; 0 omits the
// second header (no refresh expected).
func BuildARSAck(refresh uint8) []byte {
	if refresh == 0 {
		return lenPrefixed([]byte{0x3F})
	}
	return lenPrefixed([]byte{0xBF, refresh & 0x7F})
}

// BuildARSNack builds a negative registration acknowledgement with a failure
// reason (0 device not authorised, 1 user ID not valid, 2 validation timeout).
func BuildARSNack(reason uint8) []byte {
	return lenPrefixed([]byte{0xFF, reason & 0x7F})
}

// BuildARSQuery builds the server status query asking a radio to re-register.
func BuildARSQuery() []byte {
	return lenPrefixed([]byte{0x74})
}

// TMS is a Motorola Text Messaging Service PDU (UDP 4007).
type TMS struct {
	Kind         string // "text", "ack" or "availability"
	Seq          uint8  // 7-bit sequence number
	HasSeq       bool
	AckRequested bool // text: receiver must acknowledge
	Control      bool
	Address      []byte
	Encoding     uint8 // 4 = UCS-2 LE, 0 = unspecified
	Capability   uint8 // availability: device capability
	Text         string
	Raw          []byte
}

// TMS encodings.
const TMSEncodingUCS2LE = 0x04

var ErrTMS = errors.New("dmrdata: malformed TMS PDU")

// ParseTMS parses a TMS PDU including its 2-octet length prefix. Text is
// decoded as UTF-16LE.
func ParseTMS(b []byte) (TMS, error) {
	t := TMS{Raw: append([]byte(nil), b...)}
	if len(b) < 4 {
		return t, ErrTMS
	}
	n := int(binary.BigEndian.Uint16(b[0:2]))
	if n < 2 || len(b) < 2+n {
		return t, fmt.Errorf("%w: length %d, have %d", ErrTMS, n, len(b)-2)
	}
	m := b[2 : 2+n]
	h := m[0]
	more := h&0x80 != 0
	t.AckRequested = h&0x40 != 0
	t.Control = h&0x10 != 0
	typ := h & 0xF
	al := int(m[1])
	idx := 2 + al
	if idx > len(m) {
		return t, fmt.Errorf("%w: address overruns PDU", ErrTMS)
	}
	t.Address = append([]byte(nil), m[2:idx]...)

	readSeq := func() error {
		if idx >= len(m) {
			return fmt.Errorf("%w: missing sequence header", ErrTMS)
		}
		t.HasSeq = true
		t.Seq = m[idx] & 0x1F
		ext := m[idx]&0x80 != 0
		idx++
		if ext {
			if idx >= len(m) {
				return fmt.Errorf("%w: missing second sequence header", ErrTMS)
			}
			t.Seq |= m[idx] & 0x60
			t.Encoding = m[idx] & 0x1F
			idx++
		}
		return nil
	}

	switch {
	case t.Control && typ == 0x0:
		t.Kind = "availability"
		if more && idx < len(m) {
			t.Capability = m[idx] & 0x3
		}
	case t.Control && typ == 0xF:
		t.Kind = "ack"
		if more {
			if err := readSeq(); err != nil {
				return t, err
			}
		}
	case !t.Control && typ == 0x0:
		t.Kind = "text"
		if more {
			if err := readSeq(); err != nil {
				return t, err
			}
		}
		t.Text = decodeUTF16(m[idx:], false)
		// A leading CR-LF marks an empty subject line (TMS ADK §8).
		t.Text = strings.TrimPrefix(t.Text, "\r\n")
	default:
		return t, fmt.Errorf("%w: unknown PDU type control=%v type=%d", ErrTMS, t.Control, typ)
	}
	return t, nil
}

// BuildTMSText builds a text message with an empty address field.
func BuildTMSText(text string, seq uint8, ackReq bool) []byte {
	return BuildTMSTextAddr(text, seq, ackReq, nil)
}

// BuildTMSTextAddr builds a text message with the given address field. The
// sequence header always uses the two-octet form announcing UCS-2 LE.
func BuildTMSTextAddr(text string, seq uint8, ackReq bool, addr []byte) []byte {
	h := byte(0xA0)
	if ackReq {
		h |= 0x40
	}
	m := []byte{h, byte(len(addr))}
	m = append(m, addr...)
	m = append(m, 0x80|seq&0x1F, seq&0x60|TMSEncodingUCS2LE)
	m = append(m, encodeUTF16(text, false)...)
	return lenPrefixed(m)
}

// BuildTMSAck acknowledges the text message with the given sequence number.
// The first header matches what radios send (reserved bit set).
func BuildTMSAck(seq uint8) []byte {
	m := []byte{0xBF, 0x00}
	seq &= 0x7F
	if seq > 0x1F {
		m = append(m, 0x80|seq&0x1F, seq&0x60)
	} else {
		m = append(m, seq)
	}
	return lenPrefixed(m)
}

func decodeUTF16(b []byte, bigEndian bool) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		var c uint16
		if bigEndian {
			c = uint16(b[i])<<8 | uint16(b[i+1])
		} else {
			c = uint16(b[i+1])<<8 | uint16(b[i])
		}
		u = append(u, c)
	}
	// Trailing NULs are padding.
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

func encodeUTF16(s string, bigEndian bool) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, 2*len(u))
	for _, c := range u {
		if bigEndian {
			out = append(out, byte(c>>8), byte(c))
		} else {
			out = append(out, byte(c), byte(c>>8))
		}
	}
	return out
}
