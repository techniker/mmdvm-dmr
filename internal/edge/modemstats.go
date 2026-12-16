package edge

import (
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

// Live receive statistics of the hat for the modem status page: one bucket
// per second and slot over the last statsKeep seconds, filled from every
// frame the hat reports (also on slots that are not enabled, so radios on
// the wrong slot show up).

const statsKeep = 600

type statBucket struct {
	t       int64 // unix second
	voice   int
	data    int
	lost    int
	rssiSum float64
	rssiN   int
	rssiMin float64
	rssiMax float64
	bits    int
	bitErrs int
	direct  int // bursts with direct-mode (TDMA) sync
	msSync  int // bursts with MS sync
}

type modemStats struct {
	mu      sync.Mutex
	buckets [3][statsKeep]statBucket // by slot
	total   [3]struct{ voice, data, lost int }
	since   time.Time
}

func (s *modemStats) bucket(slot uint8, at time.Time) *statBucket {
	t := at.Unix()
	b := &s.buckets[slot][t%statsKeep]
	if b.t != t {
		*b = statBucket{t: t}
	}
	return b
}

// add records one frame from the hat.
func (s *modemStats) add(f mmdvm.Frame) {
	if f.Slot != 1 && f.Slot != 2 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.since.IsZero() {
		s.since = f.At
	}
	b := s.bucket(f.Slot, f.At)
	if f.Lost {
		b.lost++
		s.total[f.Slot].lost++
		return
	}
	if f.Control&mmdvm.SyncData != 0 {
		b.data++
		s.total[f.Slot].data++
	} else {
		b.voice++
		s.total[f.Slot].voice++
		for _, a := range dmr.ExtractAMBE(f.Burst[:]) {
			b.bitErrs += dmr.AMBEErrors(a)
		}
		b.bits += 141
	}
	if f.HasRSSI {
		r := -float64(f.RSSIRaw)
		if b.rssiN == 0 || r < b.rssiMin {
			b.rssiMin = r
		}
		if b.rssiN == 0 || r > b.rssiMax {
			b.rssiMax = r
		}
		b.rssiSum += r
		b.rssiN++
	}
	if f.Control&mmdvm.SyncData != 0 || f.Control&mmdvm.SyncAudio != 0 {
		if d, ok := isDirectSync(f.Burst[:]); ok {
			if d {
				b.direct++
			} else {
				b.msSync++
			}
		}
	}
}

// LiveSample is one second of one slot, for the status page.
type LiveSample struct {
	T       int64    `json:"t"` // unix second
	Slot    uint8    `json:"slot"`
	Voice   int      `json:"voice"` // voice bursts
	Data    int      `json:"data"`  // data/control bursts
	Lost    int      `json:"lost"`  // sync lost (end without terminator)
	RSSI    *float64 `json:"rssi,omitempty"`
	RSSIMin *float64 `json:"rssiMin,omitempty"`
	RSSIMax *float64 `json:"rssiMax,omitempty"`
	BER     *float64 `json:"ber,omitempty"` // % over the voice bursts of that second
	Direct  int      `json:"direct"`        // bursts with direct-mode sync
	MS      int      `json:"ms"`            // bursts with MS sync
}

// samples returns the seconds with traffic after since (unix seconds).
func (s *modemStats) samples(since int64) []LiveSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	if since < now-statsKeep {
		since = now - statsKeep
	}
	out := []LiveSample{}
	for t := since + 1; t <= now; t++ {
		for slot := uint8(1); slot <= 2; slot++ {
			b := &s.buckets[slot][t%statsKeep]
			if b.t != t || b.voice+b.data+b.lost == 0 {
				continue
			}
			ls := LiveSample{T: t, Slot: slot, Voice: b.voice, Data: b.data, Lost: b.lost, Direct: b.direct, MS: b.msSync}
			if b.rssiN > 0 {
				avg, lo, hi := b.rssiSum/float64(b.rssiN), b.rssiMin, b.rssiMax
				ls.RSSI, ls.RSSIMin, ls.RSSIMax = &avg, &lo, &hi
			}
			if b.bits > 0 {
				ber := float64(b.bitErrs) * 100 / float64(b.bits)
				ls.BER = &ber
			}
			out = append(out, ls)
		}
	}
	return out
}

// ModemLive is the modem status page data (GET /api/modem/live).
type ModemLive struct {
	Now      int64          `json:"now"`
	Online   bool           `json:"online"`
	Firmware string         `json:"firmware,omitempty"`
	Protocol uint8          `json:"protocol,omitempty"`
	Slot1FW  bool           `json:"slot1Firmware"`
	Warning  string         `json:"warning,omitempty"`
	Mode     string         `json:"mode"`
	TX       bool           `json:"tx"`
	CD       bool           `json:"carrier"`
	Lockout  bool           `json:"lockout"`
	Space    [2]uint8       `json:"bufferSpace"` // free TX buffer slots per timeslot
	Queue    [2]int         `json:"queue"`       // bursts waiting in the host per timeslot
	Faults   []string       `json:"faults"`
	Status   *time.Time     `json:"lastStatus,omitempty"`
	RXFreq   uint32         `json:"rxFrequency"` // live, offset included
	TXFreq   uint32         `json:"txFrequency"`
	RXOff    int            `json:"rxOffset"` // live
	TXOff    int            `json:"txOffset"`
	CC       uint8          `json:"colorCode"`
	Duplex   bool           `json:"duplex"`
	Slots    []int          `json:"slots"` // not []uint8: that encodes as base64
	TXSync   string         `json:"txSync"`
	Direct   map[string]any `json:"radiosDirect"` // learned per slot: radios use direct-mode sync
	Totals   map[string]any `json:"totals"`
	Since    *time.Time     `json:"countingSince,omitempty"`
	Noise    int            `json:"noiseSyncs"` // voice sync matches on noise, dropped (not calls)
	Samples  []LiveSample   `json:"samples"`
}

var modeNames = map[uint8]string{0: "idle", 1: "D-Star", 2: "DMR", 3: "YSF", 4: "P25", 5: "NXDN", 6: "POCSAG", 98: "calibration", 99: "error"}

// ModemLive reports the hat state and the receive statistics after since.
func (n *Node) ModemLive(since int64) ModemLive {
	n.mu.Lock()
	cfg := n.cfg.Modem
	n.mu.Unlock()
	l := ModemLive{Now: time.Now().Unix(), Mode: "offline", Faults: []string{}, CC: cfg.ColorCode, Duplex: cfg.Duplex,
		Slots: slotList(cfg), TXSync: cfg.TXSync, RXOff: cfg.RXOffset, TXOff: cfg.TXOffset,
		RXFreq: uint32(int(cfg.RXFrequency) + cfg.RXOffset), TXFreq: uint32(int(cfg.TXFrequency) + cfg.TXOffset)}
	if l.TXSync == "" {
		l.TXSync = "auto"
	}
	if m := n.modem.Load(); m != nil {
		st := m.Status()
		mc := m.Config()
		l.Online, l.Firmware, l.Protocol = st.Online, st.Description, st.Protocol
		l.Slot1FW = slotOneFirmware(st.Description)
		l.TX, l.CD, l.Lockout = st.TX, st.CD, st.Lockout
		l.Space = [2]uint8{st.Space1, st.Space2}
		l.Queue = [2]int{m.QueueLen(1), m.QueueLen(2)}
		if st.Faults != nil {
			l.Faults = st.Faults
		}
		if !st.LastStatus.IsZero() {
			t := st.LastStatus
			l.Status = &t
		}
		if name, ok := modeNames[st.Mode]; ok {
			l.Mode = name
		} else {
			l.Mode = "unknown"
		}
		l.RXFreq, l.TXFreq = mc.RXFreq, mc.TXFreq
		l.RXOff = int(mc.RXFreq) - int(cfg.RXFrequency)
		l.TXOff = int(mc.TXFreq) - int(cfg.TXFrequency)
	}
	if w, _ := n.slotWarn.Load().(string); w != "" {
		l.Warning = w
	}
	l.Direct = map[string]any{"1": n.rxDirect[1].Load(), "2": n.rxDirect[2].Load()}
	n.stats.mu.Lock()
	l.Totals = map[string]any{}
	for slot := 1; slot <= 2; slot++ {
		t := n.stats.total[slot]
		l.Totals[string(rune('0'+slot))] = map[string]int{"voice": t.voice, "data": t.data, "lost": t.lost}
	}
	if !n.stats.since.IsZero() {
		s := n.stats.since
		l.Since = &s
	}
	n.stats.mu.Unlock()
	l.Noise = n.eng.NoiseBursts()
	l.Samples = n.stats.samples(since)
	return l
}

// ModemLiveStatus is ModemLive for the web layer.
func (n *Node) ModemLiveStatus(since int64) any { return n.ModemLive(since) }

func slotList(m ModemCfg) []int {
	out := []int{}
	for _, s := range modemSlots(m) {
		out = append(out, int(s))
	}
	return out
}
