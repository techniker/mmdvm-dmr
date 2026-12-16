package dmr

// CSBK opcodes used by repeaters and hotspots.
const (
	CSBKOUUVReq        uint8 = 0x04
	CSBKOUUAnsRsp      uint8 = 0x05
	CSBKOCTCSBK        uint8 = 0x07
	CSBKOAhoy          uint8 = 0x1C
	CSBKOCallAlert     uint8 = 0x1F
	CSBKOCallAlertAck  uint8 = 0x20
	CSBKOAckU          uint8 = 0x21
	CSBKORadioCheck    uint8 = 0x24
	CSBKONackRsp       uint8 = 0x26
	CSBKOCallEmergency uint8 = 0x27
	CSBKOCBcast        uint8 = 0x28
	CSBKOMaint         uint8 = 0x2A
	CSBKOPClear        uint8 = 0x2E
	CSBKOPVGrant       uint8 = 0x30
	CSBKOTVGrant       uint8 = 0x31
	CSBKOBSDwnAct      uint8 = 0x38
	CSBKOPreamble      uint8 = 0x3D
)

// CSBK is a control signalling block.
type CSBK struct {
	LB, PF bool
	Opcode uint8
	FID    uint8
	Data   [8]byte // bytes 2..9
}

// Dst returns the 24-bit target address (bytes 4..6) of the common layout.
func (c CSBK) Dst() uint32 { return uint32(c.Data[2])<<16 | uint32(c.Data[3])<<8 | uint32(c.Data[4]) }

// Src returns the 24-bit source address (bytes 7..9) of the common layout.
func (c CSBK) Src() uint32 { return uint32(c.Data[5])<<16 | uint32(c.Data[6])<<8 | uint32(c.Data[7]) }

// Bytes returns the 10 byte CSBK PDU without CRC.
func (c CSBK) Bytes() [10]byte {
	var b [10]byte
	b[0] = c.Opcode & 0x3F
	if c.LB {
		b[0] |= 0x80
	}
	if c.PF {
		b[0] |= 0x40
	}
	b[1] = c.FID
	copy(b[2:], c.Data[:])
	return b
}

// ParseCSBK interprets the first 10 bytes of a CSBK PDU.
func ParseCSBK(b [10]byte) CSBK {
	c := CSBK{LB: b[0]&0x80 != 0, PF: b[0]&0x40 != 0, Opcode: b[0] & 0x3F, FID: b[1]}
	copy(c.Data[:], b[2:])
	return c
}

// DecodeBPTCCRC decodes a BPTC burst whose last two bytes carry a
// CRC-CCITT XORed with mask (CSBK, MBC, data header, PI header, rate 1/2
// UDT/response blocks).
func DecodeBPTCCRC(b []byte, mask uint16) ([12]byte, bool) {
	p, _ := BPTCDecode(b)
	if !isBurst(b) {
		return p, false
	}
	crc := CRC16CCITT(p[:10]) ^ mask
	return p, p[10] == byte(crc>>8) && p[11] == byte(crc)
}

// EncodeBPTCCRC appends CRC-CCITT XOR mask to 10 bytes and BPTC encodes
// them into b.
func EncodeBPTCCRC(data [10]byte, mask uint16, b []byte) {
	var p [12]byte
	copy(p[:], data[:])
	crc := CRC16CCITT(data[:]) ^ mask
	p[10], p[11] = byte(crc>>8), byte(crc)
	BPTCEncode(p, b)
}

// DecodeCSBK decodes a CSBK burst (BPTC, CRC mask 0xA5A5).
func DecodeCSBK(b []byte) (CSBK, bool) {
	p, ok := DecodeBPTCCRC(b, MaskCSBK)
	if !ok {
		return CSBK{}, false
	}
	var d [10]byte
	copy(d[:], p[:10])
	return ParseCSBK(d), true
}

// EncodeCSBK writes c into the info bits of a CSBK burst. Slot type and
// sync are left to the caller.
func EncodeCSBK(c CSBK, b []byte) {
	EncodeBPTCCRC(c.Bytes(), MaskCSBK, b)
}
