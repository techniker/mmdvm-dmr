package edge

import (
	"crypto/rand"
	"encoding/binary"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

// slotTracker turns raw modem frames into bursts with routing metadata
// (source, destination, stream) the way a repeater does: from the voice LC
// header, the data header, the CSBK, or late entry via embedded LC.
type slotTracker struct {
	slot     uint8
	src, dst uint32
	private  bool
	stream   uint32
	last     time.Time
	emb      dmr.EmbeddedDecoder
	known    bool
}

func randStream() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint32(b[:])
	if v == 0 {
		v = 1
	}
	return v
}

func (t *slotTracker) newStream() {
	t.stream = randStream()
	t.known = false
	t.emb.Reset()
}

// convert returns the burst and whether it should be processed.
func (t *slotTracker) convert(f mmdvm.Frame, channel string) (engine.Burst, bool) {
	b := engine.Burst{Channel: channel, Data: f.Burst, Origin: "rf", At: f.At}
	if f.HasRSSI {
		b.RSSI = -float64(f.RSSIRaw) // raw value; boards without a calibration table report positive attenuation
	}
	if f.At.Sub(t.last) > time.Second {
		t.newStream()
	}
	t.last = f.At
	switch {
	case f.Control&mmdvm.SyncData != 0:
		dt := dmr.DataType(f.Control & 0x0F)
		b.DT = dt
		switch dt {
		case dmr.DTVoiceLCHeader:
			if lc, ok := dmr.DecodeFullLC(f.Burst[:], dt); ok {
				if !t.known || lc.Src != t.src || lc.Dst != t.dst {
					t.newStream()
				}
				t.src, t.dst, t.private, t.known = lc.Src, lc.Dst, lc.FLCO == dmr.FLCOPrivate, true
			}
		case dmr.DTTerminatorLC:
			if lc, ok := dmr.DecodeFullLC(f.Burst[:], dt); ok && !t.known {
				t.src, t.dst, t.private, t.known = lc.Src, lc.Dst, lc.FLCO == dmr.FLCOPrivate, true
			}
		case dmr.DTDataHeader:
			if h, ok := dmr.DecodeDataHeader(f.Burst[:]); ok {
				t.newStream()
				t.src, t.dst, t.private, t.known = h.Src, h.Dst, !h.Group, true
			}
		case dmr.DTCSBK:
			if c, ok := dmr.DecodeCSBK(f.Burst[:]); ok {
				t.newStream()
				t.src, t.dst, t.private, t.known = c.Src(), c.Dst(), true, true
			}
		case dmr.DTIdle:
			return b, false
		}
	case f.Control&mmdvm.SyncAudio != 0:
		b.DT, b.VSeq = dmr.DTVoiceSync, 0
	default:
		b.DT, b.VSeq = dmr.DTVoice, f.Control&0x0F
		if !t.known && b.VSeq >= 1 && b.VSeq <= 4 {
			if emb, ok := dmr.DecodeEMB(f.Burst[:]); ok {
				if raw, done := t.emb.Add(emb.LCSS, dmr.GetEmbedded(f.Burst[:])); done {
					lc := dmr.ParseLC(raw)
					if lc.FLCO == dmr.FLCOGroup || lc.FLCO == dmr.FLCOPrivate {
						t.src, t.dst, t.private, t.known = lc.Src, lc.Dst, lc.FLCO == dmr.FLCOPrivate, true
					}
				}
			}
		}
	}
	b.Src, b.Dst, b.Private, b.StreamID = t.src, t.dst, t.private, t.stream
	if b.DT == dmr.DTTerminatorLC {
		t.known = false
	}
	return b, true
}

// controlFor builds the modem control byte for a burst to transmit.
func controlFor(b engine.Burst) byte {
	switch b.DT {
	case dmr.DTVoiceSync:
		return mmdvm.SyncAudio
	case dmr.DTVoice:
		return b.VSeq & 0x0F
	}
	return mmdvm.SyncData | byte(b.DT)&0x0F
}

// fixSync applies the sync pattern a hotspot must transmit: BS-sourced on a
// duplex board; on a simplex board MS-sourced (as MMDVMHost does) for radios
// in repeater mode, or the direct-mode TDMA sync of the slot for radios in
// Dual Capacity Direct Mode.
func fixSync(b *engine.Burst, duplex, direct bool, slot uint8) {
	if b.DT == dmr.DTVoice {
		return
	}
	voice := b.DT == dmr.DTVoiceSync
	var s dmr.Sync
	switch {
	case duplex && voice:
		s = dmr.SyncBSVoice
	case duplex:
		s = dmr.SyncBSData
	case direct && slot == 1 && voice:
		s = dmr.SyncTDMA1Voice
	case direct && slot == 1:
		s = dmr.SyncTDMA1Data
	case direct && voice:
		s = dmr.SyncTDMA2Voice
	case direct:
		s = dmr.SyncTDMA2Data
	case voice:
		s = dmr.SyncMSVoice
	default:
		s = dmr.SyncMSData
	}
	dmr.SetSync(b.Data[:], s)
}

// isDirectSync reports whether a received burst carries direct-mode sync
// (ok=false when the burst carries no recognisable sync).
func isDirectSync(data []byte) (direct, ok bool) {
	switch dmr.DetectSync(data) {
	case dmr.SyncTDMA1Voice, dmr.SyncTDMA1Data, dmr.SyncTDMA2Voice, dmr.SyncTDMA2Data:
		return true, true
	case dmr.SyncMSVoice, dmr.SyncMSData, dmr.SyncBSVoice, dmr.SyncBSData:
		return false, true
	}
	return false, false
}
