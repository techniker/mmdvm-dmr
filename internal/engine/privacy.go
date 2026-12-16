package engine

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
)

// Encrypted voice. The LC service options mark privacy (0x40). Motorola
// Basic Privacy (FID 0x10, no Privacy Indicator header) is decrypted with
// the configured key number. Enhanced Privacy and AES send a Privacy
// Indicator (PI) header with the algorithm and key ID; they are recognised
// and tagged but not decrypted. Encrypted voice that cannot be decrypted is
// not played (it would only be noise); the recording keeps the raw frames.

var piAlgorithms = map[byte]string{0x01: "Enhanced Privacy (ARC4)", 0x21: "Enhanced Privacy (ARC4)", 0x02: "DES", 0x22: "DES",
	0x04: "AES-128", 0x24: "AES-128", 0x05: "AES-256", 0x25: "AES-256"}

// privacyLCLocked notes the privacy marking of a voice LC. The kind of
// privacy is decided at the first voice burst (privacyDecideLocked): a
// Privacy Indicator header, if any, follows the voice header.
func (e *Engine) privacyLCLocked(c *channel, lc dmr.LC) {
	ac := c.call
	if ac == nil || lc.Options&dmr.OptPrivacy == 0 || ac.privacy || ac.lc != nil {
		return
	}
	l := lc
	ac.lc = &l
}

// privacyDecideLocked settles how the call's voice is handled.
func (e *Engine) privacyDecideLocked(c *channel) {
	ac := c.call
	if ac == nil || ac.lc == nil || ac.privacy {
		return
	}
	lc := *ac.lc
	ac.privacy = true
	tag := "encrypted"
	switch {
	case ac.pi:
		// already tagged from the PI header
		tag = ""
	case dmr.BPEncrypted(lc) && e.cfg.BasicPrivacyKey != 0:
		ac.bp = e.cfg.BasicPrivacyKey
		tag = "basic privacy"
	default:
		ac.muted = true
		if dmr.BPEncrypted(lc) {
			tag = "basic privacy (no key)"
		}
	}
	e.log.Info("encrypted voice", "channel", c.spec.ID, "src", ac.rec.Src, "dst", ac.rec.Dst,
		"fid", fmt.Sprintf("%02X", lc.FID), "options", fmt.Sprintf("%02X", lc.Options), "decryptKey", ac.bp)
	if tag != "" {
		e.tagCallLocked(c, tag)
	}
}

// piHeaderLocked handles a Privacy Indicator header (Enhanced Privacy, AES).
func (e *Engine) piHeaderLocked(c *channel, b Burst) {
	pi, ok := dmr.DecodeBPTCCRC(b.Data[:], dmr.MaskPIHeader)
	if !ok {
		return
	}
	ac := c.call
	alg := piAlgorithms[pi[0]]
	if alg == "" {
		alg = fmt.Sprintf("algorithm %02X", pi[0])
	}
	if ac == nil || ac.pi {
		return
	}
	ac.pi, ac.privacy, ac.bp, ac.muted = true, true, 0, true
	keyID := pi[2]
	mi := uint32(pi[3])<<24 | uint32(pi[4])<<16 | uint32(pi[5])<<8 | uint32(pi[6])
	key, have := e.cfg.PrivacyKeys[keyID]
	arc4 := pi[1] == dmr.FIDMotorola && pi[0]&0x07 == 0x01
	e.log.Info("privacy indicator header", "channel", c.spec.ID, "algorithm", alg, "keyID", keyID,
		"mi", fmt.Sprintf("%08X", mi), "decrypt", arc4 && have, "raw", hex.EncodeToString(pi[:]))
	switch {
	case arc4 && have:
		ac.ep = &epRx{key: key, mi: mi, ks: dmr.EPKeystream(key, mi), last: -1}
		ac.muted = false
		e.tagCallLocked(c, fmt.Sprintf("Enhanced Privacy, key ID %d", keyID))
	case arc4:
		e.tagCallLocked(c, fmt.Sprintf("encrypted: %s, key ID %d (no key)", alg, keyID))
	default:
		e.tagCallLocked(c, fmt.Sprintf("encrypted: %s, key ID %d", alg, keyID))
	}
}

// epRx follows the Enhanced Privacy keystream of a received call: the MI
// of the PI header for the first superframe, advanced after every burst F.
type epRx struct {
	key  [5]byte
	mi   uint32
	ks   dmr.EPSuperframe
	last int // VSeq of the previous voice burst, -1 before the first
}

// burst returns the keystream of the three frames of voice burst vseq (A=0).
func (p *epRx) burst(vseq uint8) [3][7]byte {
	v := int(vseq) % 6
	if p.last >= 0 && v <= p.last { // a new superframe began
		p.mi = dmr.EPNextMI(p.mi)
		p.ks = dmr.EPKeystream(p.key, p.mi)
	}
	p.last = v
	return [3][7]byte{p.ks[v*3], p.ks[v*3+1], p.ks[v*3+2]}
}

func (e *Engine) tagCallLocked(c *channel, tag string) {
	ac := c.call
	for _, t := range ac.rec.Tags {
		if t == tag {
			return
		}
	}
	ac.rec.Tags = append(ac.rec.Tags, tag)
	_ = e.st.SaveCall(ac.rec) // inserts the call if it is new; tags are kept by updates
	_ = e.st.UpdateCallMeta(ac.rec.ID, ac.rec.Tags, ac.rec.Notes)
	e.emitLocked("call_update", *ac.rec)
}

// clearAMBE returns the frames to play and record for the call.
func (ac *activeCall) clearAMBE(ambe [3][9]byte, vseq uint8) [3][9]byte {
	if ac.ep != nil {
		ks := ac.ep.burst(vseq)
		for i := range ambe {
			ambe[i] = dmr.EPApply(ambe[i], ks[i])
		}
		return ambe
	}
	if ac.bp != 0 {
		for i := range ambe {
			ambe[i] = dmr.BasicPrivacyAMBE(ambe[i], ac.bp)
		}
	}
	return ambe
}

// applyTxPrivacy sets up encryption of the dispatcher's own transmission.
func applyTxPrivacy(tx *dmr.VoiceTx, cfg Config) {
	if id := cfg.EnhancedPrivacyTxKey; id != 0 {
		if key, ok := cfg.PrivacyKeys[id]; ok {
			var b [4]byte
			_, _ = rand.Read(b[:])
			mi := binary.BigEndian.Uint32(b[:]) | 1 // never 0: the LFSR would stay 0
			tx.SetEnhancedPrivacy(id, key, mi)
			return
		}
	}
	if cfg.BasicPrivacyTX {
		tx.SetBasicPrivacy(cfg.BasicPrivacyKey)
	}
}
