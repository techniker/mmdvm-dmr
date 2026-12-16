// Package dmr implements the DMR (ETSI TS 102 361-1) layer 2 burst coding:
// sync patterns, slot type, EMB, BPTC(196,96), full and embedded link
// control, CSBK, data headers, rate 1/2, 3/4 and 1 data blocks, AMBE frame
// extraction and a voice transmission builder.
//
// The algorithms follow MMDVMHost by Jonathan Naylor G4KLX (GPLv2) and are
// cross-checked against it by golden vectors in the tests.
//
// A burst is always the 33 byte (264 bit) on-air frame, identical to the
// payload of a Homebrew DMRD packet:
//
//	bits   0..107  payload, first half (108 bits)
//	bits 108..155  sync, or EMB(8) + embedded signalling(32) + EMB(8)
//	               (data bursts: slot type(10) + sync(48) + slot type(10)
//	               occupy bits 98..165)
//	bits 156..263  payload, second half (108 bits)
package dmr

// BurstLen is the length of a DMR burst in bytes.
const BurstLen = 33

// DataType is the 4-bit slot type data type, plus two pseudo types for
// voice bursts (as used by MMDVM / Homebrew).
type DataType uint8

const (
	DTPIHeader      DataType = 0
	DTVoiceLCHeader DataType = 1
	DTTerminatorLC  DataType = 2
	DTCSBK          DataType = 3
	DTMBCHeader     DataType = 4
	DTMBCCont       DataType = 5
	DTDataHeader    DataType = 6
	DTRate12        DataType = 7
	DTRate34        DataType = 8
	DTIdle          DataType = 9
	DTRate1         DataType = 10
	DTVoiceSync     DataType = 0xF0 // voice burst A (carries sync)
	DTVoice         DataType = 0xF1 // voice bursts B-F (carry EMB)
)

var dataTypeNames = [...]string{
	"PI header", "voice LC header", "terminator with LC", "CSBK", "MBC header",
	"MBC continuation", "data header", "rate 1/2 data", "rate 3/4 data", "idle", "rate 1 data",
}

func (d DataType) String() string {
	switch {
	case int(d) < len(dataTypeNames):
		return dataTypeNames[d]
	case d == DTVoiceSync:
		return "voice sync"
	case d == DTVoice:
		return "voice"
	}
	return "reserved"
}

// CRC masks applied to the CRCs of the various PDUs (ETSI B.3.12).
const (
	MaskPIHeader       uint16 = 0x6969
	MaskCSBK           uint16 = 0xA5A5
	MaskMBCHeader      uint16 = 0xAAAA
	MaskDataHeader     uint16 = 0xCCCC
	MaskUDTLastBlock   uint16 = 0x3333
	MaskRate12DataCRC9 uint16 = 0x0F0
	MaskRate34DataCRC9 uint16 = 0x1FF
	MaskRate1DataCRC9  uint16 = 0x10F
)

// Feature set IDs.
const (
	FIDETSI   uint8 = 0x00
	FIDDMRA   uint8 = 0x10
	FIDHytera uint8 = 0x68
)

// Data packet formats (data header DPF field).
const (
	DPFUDT          uint8 = 0x0
	DPFResponse     uint8 = 0x1
	DPFUnconfirmed  uint8 = 0x2
	DPFConfirmed    uint8 = 0x3
	DPFDefinedShort uint8 = 0xD
	DPFRawShort     uint8 = 0xE
	DPFProprietary  uint8 = 0xF
)

// IdleBurst is the ETSI idle message with BS data sync, slot type zeroed
// (set it with EncodeSlotType(b, cc, DTIdle) before use).
var IdleBurst = [BurstLen]byte{
	0x53, 0xC2, 0x5E, 0xAB, 0xA8, 0x67, 0x1D, 0xC7, 0x38, 0x3B, 0xD9,
	0x36, 0x00, 0x0D, 0xFF, 0x57, 0xD7, 0x5D, 0xF5, 0xD0, 0x03, 0xF6,
	0xE4, 0x65, 0x17, 0x1B, 0x48, 0xCA, 0x6D, 0x4F, 0xC6, 0x10, 0xB4,
}

// SilenceBurst is a voice burst carrying three AMBE silence frames and an
// all-zero EMB/embedded field.
var SilenceBurst = [BurstLen]byte{
	0xB9, 0xE8, 0x81, 0x52, 0x61, 0x73, 0x00, 0x2A, 0x6B, 0xB9, 0xE8,
	0x81, 0x52, 0x60, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x73, 0x00,
	0x2A, 0x6B, 0xB9, 0xE8, 0x81, 0x52, 0x61, 0x73, 0x00, 0x2A, 0x6B,
}

// getBit reads bit i (MSB first) of p.
func getBit(p []byte, i int) byte {
	return (p[i>>3] >> (7 - uint(i&7))) & 1
}

// setBit writes bit i (MSB first) of p.
func setBit(p []byte, i int, v byte) {
	m := byte(0x80) >> uint(i&7)
	if v != 0 {
		p[i>>3] |= m
	} else {
		p[i>>3] &^= m
	}
}

func popcount32(v uint32) int {
	v = v - ((v >> 1) & 0x55555555)
	v = (v & 0x33333333) + ((v >> 2) & 0x33333333)
	return int((((v + (v >> 4)) & 0x0F0F0F0F) * 0x01010101) >> 24)
}

func isBurst(b []byte) bool { return len(b) >= BurstLen }
