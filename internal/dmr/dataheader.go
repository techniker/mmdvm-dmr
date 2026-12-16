package dmr

// DataHeader is a decoded data header (ETSI TS 102 361-1 9.2.1-9.2.13).
//
// Field use per DPF:
//
//	unconfirmed  Group, ResponseRequested, HeaderCompression, SAP, PadOctets,
//	             Dst, Src, FullMessage, BlocksToFollow, FSN
//	confirmed    as unconfirmed plus ReSync (S) and SendSeq (N(S))
//	response     Group, ResponseRequested, SAP, Dst, Src, BlocksToFollow,
//	             Class, Type, Status
//	defined/raw  Group, ResponseRequested, SAP, Dst, Src, BlocksToFollow
//	short data   (appended blocks), ReSync (S), FullMessage (F),
//	             PadOctets (bit padding); DD format / SP / DP stay in Raw[8]
//	UDT          Group, ResponseRequested, SAP, Dst, Src, PadOctets (pad
//	             nibble), BlocksToFollow (UAB+1); format and opcode in Raw
//	proprietary  SAP only; everything else in Raw
//
// Raw holds the 12 decoded bytes (CRC unmasked as received). On encode,
// Raw[0:10] is the starting point and the fields above are overlaid.
type DataHeader struct {
	Group               bool
	ResponseRequested   bool
	HeaderCompression   bool
	DPF                 uint8
	SAP                 uint8
	PadOctets           uint8
	Dst, Src            uint32
	BlocksToFollow      uint8
	FullMessage         bool
	ReSync              bool
	SendSeq             uint8
	FSN                 uint8
	Class, Type, Status uint8
	Raw                 [12]byte
}

// DecodeDataHeader decodes a data header burst (BPTC, CRC mask 0xCCCC).
func DecodeDataHeader(b []byte) (DataHeader, bool) {
	p, ok := DecodeBPTCCRC(b, MaskDataHeader)
	if !ok {
		return DataHeader{}, false
	}
	return parseDataHeader(p), true
}

func parseDataHeader(p [12]byte) DataHeader {
	h := DataHeader{Raw: p, DPF: p[0] & 0x0F}
	if h.DPF == DPFProprietary {
		h.SAP = p[0] >> 4
		return h
	}
	h.Group = p[0]&0x80 != 0
	h.ResponseRequested = p[0]&0x40 != 0
	h.SAP = p[1] >> 4
	h.Dst = uint32(p[2])<<16 | uint32(p[3])<<8 | uint32(p[4])
	h.Src = uint32(p[5])<<16 | uint32(p[6])<<8 | uint32(p[7])
	switch h.DPF {
	case DPFUnconfirmed, DPFConfirmed:
		h.HeaderCompression = p[0]&0x20 != 0
		h.PadOctets = (p[0]&0x10)<<0 | p[1]&0x0F
		h.FullMessage = p[8]&0x80 != 0
		h.BlocksToFollow = p[8] & 0x7F
		h.FSN = p[9] & 0x0F
		if h.DPF == DPFConfirmed {
			h.ReSync = p[9]&0x80 != 0
			h.SendSeq = p[9] >> 4 & 0x07
		}
	case DPFResponse:
		h.BlocksToFollow = p[8] & 0x7F
		h.Class = p[9] >> 6
		h.Type = p[9] >> 3 & 0x07
		h.Status = p[9] & 0x07
	case DPFDefinedShort, DPFRawShort:
		h.BlocksToFollow = (p[0]&0x30)<<0 | p[1]&0x0F
		h.ReSync = p[8]&0x02 != 0
		h.FullMessage = p[8]&0x01 != 0
		h.PadOctets = p[9]
	case DPFUDT:
		h.PadOctets = p[8] >> 3
		h.BlocksToFollow = p[8]&0x03 + 1
	}
	return h
}

// Bytes returns the 10 header bytes (without CRC) built from the fields.
func (h DataHeader) Bytes() [10]byte {
	var p [10]byte
	copy(p[:], h.Raw[:10])
	dpf := h.DPF & 0x0F
	if dpf == DPFProprietary {
		p[0] = h.SAP<<4 | dpf
		return p
	}
	p[0] = p[0]&0x30 | dpf
	if h.Group {
		p[0] |= 0x80
	}
	if h.ResponseRequested {
		p[0] |= 0x40
	}
	p[1] = h.SAP<<4 | p[1]&0x0F
	p[2], p[3], p[4] = byte(h.Dst>>16), byte(h.Dst>>8), byte(h.Dst)
	p[5], p[6], p[7] = byte(h.Src>>16), byte(h.Src>>8), byte(h.Src)
	switch dpf {
	case DPFUnconfirmed, DPFConfirmed:
		p[0] &^= 0x30
		if h.HeaderCompression {
			p[0] |= 0x20
		}
		p[0] |= h.PadOctets & 0x10
		p[1] = h.SAP<<4 | h.PadOctets&0x0F
		p[8] = h.BlocksToFollow & 0x7F
		if h.FullMessage {
			p[8] |= 0x80
		}
		p[9] = h.FSN & 0x0F
		if dpf == DPFConfirmed {
			p[9] |= (h.SendSeq & 0x07) << 4
			if h.ReSync {
				p[9] |= 0x80
			}
		}
	case DPFResponse:
		p[0] &^= 0x30
		p[1] &= 0xF0
		p[8] = h.BlocksToFollow & 0x7F
		p[9] = h.Class<<6 | (h.Type&0x07)<<3 | h.Status&0x07
	case DPFDefinedShort, DPFRawShort:
		p[0] = p[0]&^0x30 | h.BlocksToFollow&0x30
		p[1] = h.SAP<<4 | h.BlocksToFollow&0x0F
		p[8] &^= 0x03
		if h.ReSync {
			p[8] |= 0x02
		}
		if h.FullMessage {
			p[8] |= 0x01
		}
		p[9] = h.PadOctets
	case DPFUDT:
		p[0] &^= 0x30
		uab := uint8(0)
		if h.BlocksToFollow > 0 {
			uab = (h.BlocksToFollow - 1) & 0x03
		}
		p[8] = (h.PadOctets&0x1F)<<3 | p[8]&0x04 | uab
	}
	return p
}

// EncodeDataHeader writes h with its CRC into the info bits of a data
// header burst. Slot type and sync are the caller's job.
func EncodeDataHeader(h DataHeader, b []byte) {
	EncodeBPTCCRC(h.Bytes(), MaskDataHeader, b)
}
