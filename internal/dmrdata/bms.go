package dmrdata

import (
	"encoding/binary"
	"errors"
)

// Motorola IMPRES over-the-air battery management (UDP 4012).
//
// Exchange: dispatcher DISCOVERY -> radio REGISTRATION -> dispatcher
// REGISTRATION_ACK (hash of the registration ID) -> dispatcher QUERY ->
// radio QUERY_REPLY. Works only with IMPRES batteries; the radio must have
// over-the-air battery management enabled in its codeplug. Layout follows the
// reverse-engineered implementation in node-dmr-lib (rick51231).

// PortBMS is the IMPRES battery management UDP port.
const PortBMS = 4012

const (
	BMSDiscovery    = 0x01
	BMSRegistration = 0x02
	BMSRegAck       = 0x03
	BMSQuery        = 0x04
	BMSQueryReply   = 0x05
)

// BMS reply status codes.
var BMSStatusText = map[uint8]string{
	0x00: "ok", 0x01: "failure", 0x02: "in charger", 0x03: "battery not found",
	0x04: "pending personality", 0x05: "target not registered", 0x06: "source not registered",
	0x07: "non-IMPRES battery", 0x08: "bad syntax", 0x09: "index out of range",
	0x0A: "timeout", 0x0B: "battery data error", 0x0C: "battery mismatch",
}

// BMSPacket is a decoded battery management PDU.
type BMSPacket struct {
	Type uint8
	// Registration
	Code   uint8   // 0x02 IMPRES, 0x01 non-IMPRES
	RegID  [3]byte // registration ID, hashed in the ACK
	Serial string  // battery serial (hex), IMPRES only
	// Query reply
	ReqID     uint16
	Status    uint8
	Percent   *int
	Voltage   *float64
	TempC     *float64
	ChargeMAh *int
}

var ErrBMS = errors.New("dmrdata: malformed battery management PDU")

// BuildBMSDiscovery asks a radio to register its battery.
func BuildBMSDiscovery() []byte { return []byte{BMSDiscovery, 0x00} }

// BuildBMSRegAck acknowledges a registration.
func BuildBMSRegAck(regID [3]byte) []byte {
	h := bmsRegisterHash(regID[:])
	return []byte{BMSRegAck, 0x02, h[0], h[1], h[2]}
}

// BuildBMSQuery requests the dynamic battery data (charge, voltage, temperature).
func BuildBMSQuery(reqID uint16) []byte {
	b := []byte{BMSQuery, 0, 0, 0x01, 0x01, 0x02}
	binary.LittleEndian.PutUint16(b[1:], reqID)
	return b
}

// ParseBMS decodes a battery management PDU.
func ParseBMS(b []byte) (BMSPacket, error) {
	var p BMSPacket
	if len(b) < 1 {
		return p, ErrBMS
	}
	p.Type = b[0]
	body := b[1:]
	switch p.Type {
	case BMSRegistration:
		if len(body) < 14 {
			return p, ErrBMS
		}
		p.Code = body[10]
		copy(p.RegID[:], body[11:14])
		if len(body) >= 20 {
			const hexd = "0123456789ABCDEF"
			for i := 19; i >= 14; i-- {
				p.Serial += string([]byte{hexd[body[i]>>4], hexd[body[i]&15]})
			}
		}
	case BMSQueryReply:
		if len(body) < 3 {
			return p, ErrBMS
		}
		p.ReqID = binary.LittleEndian.Uint16(body)
		p.Status = body[2]
		if p.Status != 0 {
			return p, nil
		}
		off := 0 // dynamic-only reply is 91 bytes; static+dynamic inserts 21 bytes at offset 10
		switch {
		case len(b) >= 112:
			off = 21
		case len(b) >= 91:
		default:
			return p, nil
		}
		pct := int(b[90+off])
		if pct <= 100 {
			p.Percent = &pct
		}
		raw := binary.LittleEndian.Uint16(b[38+off:])
		v := float64(raw)/100 + 0.135
		p.Voltage = &v
		t := float64(int8(b[41+off])) + float64(b[40+off])/256
		p.TempC = &t
		rs := float64(binary.LittleEndian.Uint16(b[10+off:])) / 100000
		if rs > 0 {
			mah := int(1000 * float64(b[12+off]) / (2048 * rs))
			p.ChargeMAh = &mah
		}
	case BMSDiscovery, BMSRegAck, BMSQuery:
	default:
		return p, ErrBMS
	}
	return p, nil
}

// bmsRegisterHash is the 3-byte registration hash (RC4 keyed with a key
// derived from fixed constants).
func bmsRegisterHash(regID []byte) []byte {
	key := rc4Stream(append([]byte{147, 236, 118, 219, 93, 197}, 56, 93, 156, 135), []byte{67, 89, 90, 59, 113})
	return rc4Stream(append(append([]byte{}, key...), regID...), regID)
}

// rc4Stream keys RC4 with k, discards 256 bytes and XORs in.
func rc4Stream(k, in []byte) []byte {
	var s [256]byte
	for i := range s {
		s[i] = byte(i)
	}
	j := byte(0)
	for i := 0; i < 256; i++ {
		j += s[i] + k[i%len(k)]
		s[i], s[j] = s[j], s[i]
	}
	var a, b byte
	next := func() byte {
		a++
		b += s[a]
		s[a], s[b] = s[b], s[a]
		return s[s[a]+s[b]]
	}
	for i := 0; i < 256; i++ {
		next()
	}
	out := make([]byte, len(in))
	for i := range in {
		out[i] = in[i] ^ next()
	}
	return out
}
