package dmrdata

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// LRRP document identifiers (odd values: no constant data table).
const (
	LRRPImmediateRequest  = 0x04
	LRRPImmediateReport   = 0x06
	LRRPTriggeredRequest  = 0x08
	LRRPTriggeredAnswer   = 0x0A
	LRRPTriggeredReport   = 0x0C
	LRRPStopRequest       = 0x0E
	LRRPStopAnswer        = 0x10
	LRRPUnsolicitedReport = 0x12
	LRRPProtocolRequest   = 0x14
	LRRPProtocolReport    = 0x15
	lrrpNCDT              = 0x01
)

// LRRPReport is a decoded LRRP (MBXML) document.
type LRRPReport struct {
	// Kind: immediate_request, immediate, triggered_request, trigger_ack,
	// triggered, stop_request, stop_ack, unsolicited, protocol_request,
	// protocol_report or unknown.
	Kind       string
	DocID      uint32
	RequestID  []byte
	Result     int // result code, 0 = success (also when absent)
	HasResult  bool
	ResultInfo []byte // operation-error data

	HasPos   bool
	Lat, Lon float64  // degrees, WGS84
	Alt      *float64 // metres
	SpeedKmh *float64 // horizontal speed
	SpeedVrt *float64 // vertical speed, m/s
	Heading  *float64 // degrees, 2 degree resolution
	RadiusM  *float64 // horizontal uncertainty
	LevConf  *int     // level of confidence, percent
	Time     *time.Time

	Interval *uint32 // triggered request: periodic interval in seconds

	// Battery is not carried by LRRP; it stays nil.
	Battery *int

	// Truncated is set when parsing stopped at an unknown token or at the
	// end of input; fields decoded so far are kept.
	Truncated    bool
	UnknownToken int
}

var ErrLRRP = errors.New("dmrdata: malformed LRRP document")

type mbReader struct {
	b   []byte
	i   int
	err bool
}

func (r *mbReader) byte1() byte {
	if r.i >= len(r.b) {
		r.err = true
		return 0
	}
	v := r.b[r.i]
	r.i++
	return v
}

func (r *mbReader) bytes(n int) []byte {
	if n < 0 || n > len(r.b)-r.i {
		r.err = true
		r.i = len(r.b)
		return nil
	}
	v := r.b[r.i : r.i+n]
	r.i += n
	return v
}

// uintvar: 7 bits per octet, MSB first, bit 7 = continuation.
func (r *mbReader) uintvar() uint32 {
	var v uint64
	for k := 0; k < 5; k++ {
		c := r.byte1()
		if r.err {
			return 0
		}
		v = v<<7 | uint64(c&0x7F)
		if c&0x80 == 0 {
			return uint32(v)
		}
	}
	r.err = true
	return 0
}

// length reads a uintvar used as a length. Values beyond the document are
// capped just above its size: they stay invalid, but fit a 32-bit int.
func (r *mbReader) length() int {
	return int(min(r.uintvar(), uint32(len(r.b)+1)))
}

// sintvar: as uintvar, the first octet carries the sign in bit 6.
func (r *mbReader) sintvar() (int64, bool) {
	first := r.byte1()
	if r.err {
		return 0, false
	}
	neg := first&0x40 != 0
	v := uint64(first & 0x3F)
	c := first
	for k := 0; c&0x80 != 0; k++ {
		if k == 5 {
			r.err = true
			return 0, neg
		}
		c = r.byte1()
		if r.err {
			return 0, neg
		}
		v = v<<7 | uint64(c&0x7F)
	}
	if neg {
		return -int64(v), true
	}
	return int64(v), false
}

func (r *mbReader) fraction() float64 {
	start := r.i
	d := r.uintvar()
	return float64(d) / math.Pow(128, float64(r.i-start))
}

func (r *mbReader) ufloatvar() float64 {
	i := float64(r.uintvar())
	return i + r.fraction()
}

func (r *mbReader) sfloatvar() float64 {
	i, neg := r.sintvar()
	v := math.Abs(float64(i)) + r.fraction()
	if neg {
		return -v
	}
	return v
}

// decodeLat: sign-magnitude, 31-bit magnitude scaled to 90 degrees.
func decodeLat(b []byte) float64 {
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	d := float64(v&0x7FFFFFFF) * 90 / (1 << 31)
	if v&0x80000000 != 0 {
		d = -d
	}
	return d
}

// decodeLon: two's complement, scaled to 360 degrees per 2^32.
func decodeLon(b []byte) float64 {
	v := int32(uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]))
	return float64(v) * 360 / (1 << 32)
}

func encodeLat(lat float64) []byte {
	m := math.Abs(lat)
	var v uint32
	if m >= 90 {
		v = 0x7FFFFFFF
	} else {
		v = uint32(m * (1 << 31) / 90)
	}
	if lat < 0 {
		v |= 0x80000000
	}
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

func encodeLon(lon float64) []byte {
	v := uint32(int32(lon * (1 << 32) / 360))
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// decodeInfoTime: 40 bits = year(14) month(4) day(5) hour(5) min(6) sec(6), UTC.
func decodeInfoTime(b []byte) *time.Time {
	var v uint64
	for _, c := range b[:5] {
		v = v<<8 | uint64(c)
	}
	sec := int(v & 0x3F)
	min := int(v >> 6 & 0x3F)
	hour := int(v >> 12 & 0x1F)
	day := int(v >> 17 & 0x1F)
	mon := int(v >> 22 & 0xF)
	year := int(v >> 26)
	if mon < 1 || mon > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return nil
	}
	t := time.Date(year, time.Month(mon), day, hour, min, sec, 0, time.UTC)
	return &t
}

func encodeInfoTime(t time.Time) []byte {
	t = t.UTC()
	v := uint64(t.Year())<<26 | uint64(t.Month())<<22 | uint64(t.Day())<<17 |
		uint64(t.Hour())<<12 | uint64(t.Minute())<<6 | uint64(t.Second())
	return []byte{byte(v >> 32), byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

func lrrpKind(doc uint32) (string, bool) {
	switch doc &^ lrrpNCDT {
	case LRRPImmediateRequest:
		return "immediate_request", true
	case LRRPImmediateReport:
		return "immediate", false
	case LRRPTriggeredRequest:
		return "triggered_request", true
	case LRRPTriggeredAnswer:
		return "trigger_ack", false
	case LRRPTriggeredReport:
		return "triggered", false
	case LRRPStopRequest:
		return "stop_request", true
	case LRRPStopAnswer:
		return "stop_ack", false
	case LRRPUnsolicitedReport:
		return "unsolicited", false
	case LRRPProtocolRequest:
		return "protocol_request", true
	}
	return "unknown", false
}

func fptr(v float64) *float64 { return &v }

// ParseLRRP decodes the first LRRP document in b. Unknown tokens stop
// decoding without error (Truncated is set); an error is returned only when
// the document framing itself is unusable. It never panics.
func ParseLRRP(b []byte) (LRRPReport, error) {
	var rep LRRPReport
	r := &mbReader{b: b}
	rep.DocID = r.uintvar()
	n := r.length()
	if r.err {
		return rep, fmt.Errorf("%w: short document header", ErrLRRP)
	}
	kind, isRequest := lrrpKind(rep.DocID)
	rep.Kind = kind
	if rep.DocID > 0x15 || rep.DocID < 0x04 {
		return rep, fmt.Errorf("%w: document id 0x%x is not LRRP", ErrLRRP, rep.DocID)
	}
	if n > len(b)-r.i {
		n = len(b) - r.i
		rep.Truncated = true
	}
	body := &mbReader{b: b[r.i : r.i+n]}
	if rep.DocID&lrrpNCDT == 0 {
		// Constant data table: length then table (or 1 = reuse previous).
		cdt := body.length()
		if cdt > 1 {
			body.bytes(cdt)
		}
		if body.err {
			return rep, fmt.Errorf("%w: bad constant data table", ErrLRRP)
		}
	}

	for body.i < len(body.b) && !body.err {
		tok := body.byte1()
		if !parseCommonToken(body, tok, &rep) {
			var ok bool
			if isRequest {
				ok = parseRequestToken(body, tok, &rep)
			} else {
				ok = parseReportToken(body, tok, &rep)
			}
			if !ok {
				rep.Truncated = true
				rep.UnknownToken = int(tok)
				break
			}
		}
	}
	if body.err {
		rep.Truncated = true
	}
	return rep, nil
}

func parseCommonToken(r *mbReader, tok byte, rep *LRRPReport) bool {
	switch tok {
	case 0x22: // request-id, opaque
		l := r.length()
		rep.RequestID = append([]byte(nil), r.bytes(l)...)
	case 0x23: // request-id, 1 octet
		rep.RequestID = append([]byte(nil), r.bytes(1)...)
	case 0x24: // request-id, constant table reference
		r.uintvar()
	default:
		return false
	}
	return true
}

func parseRequestToken(r *mbReader, tok byte, rep *LRRPReport) bool {
	switch tok {
	case 0x31: // interval
		v := r.uintvar()
		if !r.err {
			rep.Interval = &v
		}
	case 0x33, 0x34, 0x50, 0x51, 0x52, 0x53, 0x54, 0x57, 0x62, 0x64,
		0x66, 0x69, 0x74, 0x76:
		// flags without value
	case 0x3F, 0x42, 0x4A, 0x55, 0x5F, 0x67, 0x71:
		r.uintvar()
	case 0x56, 0x60, 0x68, 0x72:
		r.ufloatvar()
	case 0x61, 0x73:
		r.byte1()
	default:
		return false
	}
	return true
}

func parseReportToken(r *mbReader, tok byte, rep *LRRPReport) bool {
	pos := func() {
		p := r.bytes(8)
		if p != nil {
			rep.Lat, rep.Lon, rep.HasPos = decodeLat(p[0:4]), decodeLon(p[4:8]), true
		}
	}
	switch tok {
	case 0x34, 0x35: // info-time
		if p := r.bytes(5); p != nil {
			rep.Time = decodeInfoTime(p)
		}
	case 0x36: // protocol-version
		r.uintvar()
	case 0x37: // result with result-code
		rep.Result, rep.HasResult = int(r.uintvar()), true
	case 0x38: // result, code 0 implied
		rep.Result, rep.HasResult = 0, true
	case 0x39: // operation-error: result-code + opaque info
		rep.Result, rep.HasResult = int(r.uintvar()), true
		l := r.length()
		rep.ResultInfo = append([]byte(nil), r.bytes(l)...)
	case 0x51: // circle-2d: lat, lon, radius
		pos()
		rep.RadiusM = fptr(r.ufloatvar())
	case 0x54: // circle-3d: lat, lon, radius, altitude
		pos()
		rep.RadiusM = fptr(r.ufloatvar())
		rep.Alt = fptr(r.sfloatvar())
	case 0x55: // circle-3d: lat, lon, radius, altitude, altitude accuracy
		pos()
		rep.RadiusM = fptr(r.ufloatvar())
		rep.Alt = fptr(r.sfloatvar())
		r.ufloatvar()
	case 0x56: // direction-hor, 2 degree units
		v := r.byte1()
		rep.Heading = fptr(float64(v) * 2)
	case 0x65: // lev-conf
		v := int(r.byte1())
		rep.LevConf = &v
	case 0x66: // point-2d
		pos()
	case 0x69: // point-3d
		pos()
		rep.Alt = fptr(r.sfloatvar())
	case 0x6A: // point-3d with altitude accuracy
		pos()
		rep.Alt = fptr(r.sfloatvar())
		r.ufloatvar()
	case 0x6B: // vendor uint8
		r.byte1()
	case 0x6C: // speed-hor, m/s
		rep.SpeedKmh = fptr(r.ufloatvar() * 3.6)
	case 0x70: // speed-vrt, m/s
		rep.SpeedVrt = fptr(r.sfloatvar())
	default:
		return false
	}
	return true
}

func putUintvar(v uint32) []byte {
	var tmp [5]byte
	i := len(tmp) - 1
	tmp[i] = byte(v & 0x7F)
	v >>= 7
	for v != 0 {
		i--
		tmp[i] = byte(v&0x7F) | 0x80
		v >>= 7
	}
	return append([]byte(nil), tmp[i:]...)
}

func lrrpDoc(doc uint32, body []byte) []byte {
	out := putUintvar(doc)
	out = append(out, putUintvar(uint32(len(body)))...)
	return append(out, body...)
}

func lrrpRequestID(id []byte) []byte {
	out := []byte{0x22}
	out = append(out, putUintvar(uint32(len(id)))...)
	return append(out, id...)
}

// BuildLRRPImmediate builds an immediate location request asking for
// accuracy, time and horizontal speed.
func BuildLRRPImmediate(reqID []byte) []byte {
	body := append(lrrpRequestID(reqID), 0x51, 0x62)
	return lrrpDoc(LRRPImmediateRequest|lrrpNCDT, body)
}

// BuildLRRPTriggeredPeriodic builds a triggered request for periodic reports
// every intervalSec seconds, asking for accuracy, time and horizontal speed.
func BuildLRRPTriggeredPeriodic(reqID []byte, intervalSec int) []byte {
	return buildLRRPTriggered(reqID, intervalSec, true)
}

func buildLRRPTriggered(reqID []byte, intervalSec int, info bool) []byte {
	if intervalSec < 0 {
		intervalSec = 0
	}
	body := lrrpRequestID(reqID)
	if info {
		body = append(body, 0x51, 0x62)
	}
	body = append(body, 0x34, 0x31)
	body = append(body, putUintvar(uint32(intervalSec))...)
	return lrrpDoc(LRRPTriggeredRequest|lrrpNCDT, body)
}

// BuildLRRPStop builds a triggered location stop request.
func BuildLRRPStop(reqID []byte) []byte {
	return lrrpDoc(LRRPStopRequest|lrrpNCDT, lrrpRequestID(reqID))
}

// LRRPResultText names LRRP result codes (names as used by SDRTrunk / Moto.Net).
func LRRPResultText(code int) string {
	switch code {
	case 0x00:
		return "success"
	case 0x0A:
		return "invalid request"
	case 0x0F:
		return "unrecognised error"
	case 0x10:
		return "no GPS fix"
	case 0x16:
		return "duplicate request (trigger already active)"
	case 0x200:
		return "GPS initialising"
	}
	return "result 0x" + strconvHex(code)
}

func strconvHex(v int) string {
	const d = "0123456789ABCDEF"
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{d[v&15]}, b...)
		v >>= 4
	}
	return string(b)
}
