package dmr

import "math/bits"

// Sync identifies the 48-bit synchronisation pattern of a burst.
type Sync int

const (
	SyncNone Sync = iota
	SyncBSVoice
	SyncBSData
	SyncMSVoice
	SyncMSData
	SyncTDMA1Voice
	SyncTDMA1Data
	SyncTDMA2Voice
	SyncTDMA2Data
)

// syncPatterns holds the 48-bit patterns, indexed by Sync.
var syncPatterns = [...]uint64{
	0,
	0x755FD7DF75F7, // BS sourced voice
	0xDFF57D75DF5D, // BS sourced data
	0x7F7D5DD57DFD, // MS sourced voice
	0xD5D7F77FD757, // MS sourced data
	0x5D577F7757FF, // TDMA direct mode slot 1 voice
	0xF7FDD5DDFD55, // TDMA direct mode slot 1 data
	0x7DFFD5F55D5F, // TDMA direct mode slot 2 voice
	0xD7557F5FF7F5, // TDMA direct mode slot 2 data
}

var syncNames = [...]string{"none", "BS voice", "BS data", "MS voice", "MS data",
	"TDMA1 voice", "TDMA1 data", "TDMA2 voice", "TDMA2 data"}

func (s Sync) String() string {
	if s >= 0 && int(s) < len(syncNames) {
		return syncNames[s]
	}
	return "invalid"
}

// IsVoice reports whether s is a voice sync pattern.
func (s Sync) IsVoice() bool {
	return s == SyncBSVoice || s == SyncMSVoice || s == SyncTDMA1Voice || s == SyncTDMA2Voice
}

// IsData reports whether s is a data sync pattern.
func (s Sync) IsData() bool {
	return s == SyncBSData || s == SyncMSData || s == SyncTDMA1Data || s == SyncTDMA2Data
}

// maxSyncErrors is the number of bit errors tolerated by DetectSync.
const maxSyncErrors = 4

// syncField returns burst bits 108..155 as a 48-bit integer.
func syncField(b []byte) uint64 {
	return uint64(b[13]&0x0F)<<44 | uint64(b[14])<<36 | uint64(b[15])<<28 |
		uint64(b[16])<<20 | uint64(b[17])<<12 | uint64(b[18])<<4 | uint64(b[19]>>4)
}

// DetectSync returns the sync pattern present in b, tolerating up to 4 bit
// errors. It returns SyncNone if no pattern matches or b is too short.
func DetectSync(b []byte) Sync {
	if !isBurst(b) {
		return SyncNone
	}
	f := syncField(b)
	best, bestErr := SyncNone, maxSyncErrors+1
	for s := SyncBSVoice; s <= SyncTDMA2Data; s++ {
		if e := bits.OnesCount64(f ^ syncPatterns[s]); e < bestErr {
			best, bestErr = s, e
		}
	}
	return best
}

// SetSync writes the sync pattern s into b. SyncNone leaves b unchanged.
func SetSync(b []byte, s Sync) {
	if !isBurst(b) || s <= SyncNone || int(s) >= len(syncPatterns) {
		return
	}
	p := syncPatterns[s]
	b[13] = b[13]&0xF0 | byte(p>>44)&0x0F
	b[14] = byte(p >> 36)
	b[15] = byte(p >> 28)
	b[16] = byte(p >> 20)
	b[17] = byte(p >> 12)
	b[18] = byte(p >> 4)
	b[19] = b[19]&0x0F | byte(p<<4)
}

// VoiceSync returns the voice sync for BS (ms=false) or MS (ms=true) sourced
// transmissions.
func VoiceSync(ms bool) Sync {
	if ms {
		return SyncMSVoice
	}
	return SyncBSVoice
}

// DataSync returns the data sync for BS (ms=false) or MS (ms=true) sourced
// transmissions.
func DataSync(ms bool) Sync {
	if ms {
		return SyncMSData
	}
	return SyncBSData
}
