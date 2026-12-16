package dmr

// DefaultVoiceHeaders is the number of voice LC header bursts sent by
// default (as MMDVMHost in duplex mode).
const DefaultVoiceHeaders = 3

// VoiceTx builds the bursts of one voice transmission: voice LC headers,
// superframes of voice bursts A-F and a terminator with LC.
type VoiceTx struct {
	bp uint8 // Basic Privacy key number, 0 = clear
	ep *epTx // Enhanced Privacy (ARC4), nil = off
	// NumHeaders is the number of bursts returned by Header.
	NumHeaders int

	lc      LC
	cc      uint8
	ms      bool
	frags   [4][4]byte
	pending *[4][4]byte
	n       uint8 // next burst index 0..5
	seq     uint8 // index of the last returned burst
}

// NewVoiceTx returns a builder for lc on colour code cc. ms selects MS
// sourced sync patterns; a repeater or hotspot transmitting on RF uses BS
// sourced sync (ms=false).
func NewVoiceTx(lc LC, cc uint8, ms bool) *VoiceTx {
	return &VoiceTx{
		NumHeaders: DefaultVoiceHeaders,
		lc:         lc,
		cc:         cc & 0x0F,
		ms:         ms,
		frags:      EncodeEmbeddedLC(lc.Bytes()),
	}
}

// SetBasicPrivacy encrypts the transmission with Motorola Basic Privacy key
// number n (1..255; 0 leaves it clear): the LC gets the Motorola FID and
// the privacy service option, and every AMBE frame is encrypted. Call it
// before the first header.
func (v *VoiceTx) SetBasicPrivacy(n uint8) {
	if n == 0 {
		return
	}
	v.bp = n
	v.lc.FID = FIDMotorola
	v.lc.Options |= OptPrivacy
	v.frags = EncodeEmbeddedLC(v.lc.Bytes())
}

type epTx struct {
	keyID uint8
	key   [5]byte
	mi    uint32
	ks    EPSuperframe
}

// SetEnhancedPrivacy encrypts the transmission with Motorola Enhanced
// Privacy (ARC4): key ID and 40-bit key as in the radios, mi the random
// message indicator of this call. Call it before the first header; send
// PIHeader after the headers.
func (v *VoiceTx) SetEnhancedPrivacy(keyID uint8, key [5]byte, mi uint32) {
	v.bp = 0
	v.ep = &epTx{keyID: keyID, key: key, mi: mi, ks: EPKeystream(key, mi)}
	v.lc.FID = FIDMotorola
	v.lc.Options |= OptPrivacy
	v.frags = EncodeEmbeddedLC(v.lc.Bytes())
}

// PIHeader returns the Privacy Indicator header burst, or nil when the
// transmission is not sent with Enhanced Privacy.
func (v *VoiceTx) PIHeader() []byte {
	if v.ep == nil {
		return nil
	}
	b := make([]byte, BurstLen)
	EncodeBPTCCRC(EncodePIHeader(AlgARC4, v.ep.keyID, v.ep.mi, v.lc.Dst), MaskPIHeader, b)
	EncodeSlotType(b, v.cc, DTPIHeader)
	SetSync(b, DataSync(v.ms))
	return b
}

// LC returns the link control of the transmission.
func (v *VoiceTx) LC() LC { return v.lc }

// SetEmbeddedLC replaces the 72-bit LC carried in bursts B-E (e.g. a
// talker alias or GPS LC). It takes effect at the next superframe.
func (v *VoiceTx) SetEmbeddedLC(raw [9]byte) {
	f := EncodeEmbeddedLC(raw)
	v.pending = &f
}

func (v *VoiceTx) dataBurst(dt DataType) []byte {
	b := make([]byte, BurstLen)
	EncodeFullLC(v.lc, dt, b)
	EncodeSlotType(b, v.cc, dt)
	SetSync(b, DataSync(v.ms))
	return b
}

// Header returns NumHeaders identical voice LC header bursts and restarts
// the voice burst sequence at A.
func (v *VoiceTx) Header() [][]byte {
	n := v.NumHeaders
	if n < 1 {
		n = 1
	}
	h := v.dataBurst(DTVoiceLCHeader)
	out := make([][]byte, n)
	out[0] = h
	for i := 1; i < n; i++ {
		out[i] = append([]byte(nil), h...)
	}
	v.n = 0
	return out
}

// Next returns the next voice burst (A..F in rotation) carrying ambe.
// Burst A carries voice sync; B-E carry EMB and the embedded LC
// fragments; F carries EMB with a null embedded fragment.
func (v *VoiceTx) Next(ambe [3][9]byte) []byte {
	b := make([]byte, BurstLen)
	n := v.n
	switch {
	case v.ep != nil:
		for i := range ambe {
			ambe[i] = EPApply(ambe[i], v.ep.ks[int(n)*3+i])
		}
		if n == 5 { // next superframe: new message indicator
			v.ep.mi = EPNextMI(v.ep.mi)
			v.ep.ks = EPKeystream(v.ep.key, v.ep.mi)
		}
	case v.bp != 0:
		for i := range ambe {
			ambe[i] = BasicPrivacyAMBE(ambe[i], v.bp)
		}
	}
	InsertAMBE(b, ambe)
	switch {
	case n == 0:
		SetSync(b, VoiceSync(v.ms))
	case n <= 4:
		if n == 1 && v.pending != nil {
			v.frags = *v.pending
			v.pending = nil
		}
		EncodeEMB(EMB{CC: v.cc, LCSS: EmbeddedLCSS(int(n - 1))}, b)
		SetEmbedded(b, v.frags[n-1])
	default:
		EncodeEMB(EMB{CC: v.cc, LCSS: LCSSSingle}, b)
		SetEmbedded(b, [4]byte{})
	}
	v.seq = n
	v.n = (n + 1) % 6
	return b
}

// Terminator returns the terminator with LC burst.
func (v *VoiceTx) Terminator() []byte {
	return v.dataBurst(DTTerminatorLC)
}

// Seq returns the index (0..5 for A..F) of the last burst returned by Next.
func (v *VoiceTx) Seq() uint8 { return v.seq }
