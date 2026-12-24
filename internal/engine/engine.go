// Package engine is the dispatch core shared by dmr-edge and dmr-hub.
//
// Every DMR burst seen on a channel (received from RF or the network, or
// transmitted by a dispatcher) is passed to Observe. The engine tracks calls,
// records raw AMBE, feeds live audio to listeners, decodes data services
// (ARS, TMS, LRRP), tracks emergencies and runs dispatcher transmissions.
// Forwarding between transports is the node's job (edge or hub).
package engine

import (
	"log/slog"
	"sort"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// Burst is one 60 ms DMR burst with its routing metadata.
type Burst struct {
	Channel  string
	Src, Dst uint32
	Private  bool
	DT       dmr.DataType // DTVoiceSync / DTVoice / data types
	VSeq     uint8        // voice sequence 0..5 (A..F)
	StreamID uint32
	Data     [33]byte
	BER      float64 // optional, from the transport
	RSSI     float64 // dBm, 0 = unknown
	Origin   string  // rf | network | dispatcher
	At       time.Time
}

// ChannelSpec registers a channel with the engine.
type ChannelSpec struct {
	ID     string
	Name   string
	Node   string
	Slot   uint8
	CC     uint8
	Send   func(b Burst) error // transmit a burst on this channel (RF or network)
	Online func() bool
	// Radio groups channels that share one transmitter/receiver (both
	// timeslots of a simplex hotspot): only one of them can be on air, so
	// each counts as busy while another is receiving or transmitting.
	Radio string
	// Clear channels never send encrypted voice (an analog radio would only
	// play noise).
	Clear bool
}

// Config holds dispatch settings.
type Config struct {
	DispatcherID     uint32
	HangTime         time.Duration
	PTTTimeout       time.Duration
	ARSEnabled       bool
	LocatePeriod     time.Duration // automatic periodic LRRP after ARS registration (0 = off)
	DataPreambles    int           // preamble CSBKs before data
	BatteryPoll      time.Duration // IMPRES battery query interval (0 = off)
	EmergencyAutoAck bool          // acknowledge MOTOTRBO emergency alarms on air once an operator acknowledges them
	// RemoteMonitorFrame is the CSBK that makes a radio open its microphone
	// and call back (see ParseCSBKTemplate); empty = not available.
	RemoteMonitorFrame string
	RecordRetention    time.Duration
	Talkgroups         []model.Talkgroup
	// BasicPrivacyKey is the Motorola Basic Privacy key number (1..255, 0 =
	// none): received BP calls are decrypted with it; with BasicPrivacyTX
	// the dispatcher's own voice is sent encrypted.
	BasicPrivacyKey uint8
	BasicPrivacyTX  bool
	// PrivacyKeys are Enhanced Privacy (ARC4) keys by key ID: received calls
	// with a known key ID are decrypted; EnhancedPrivacyTxKey (key ID, 0 =
	// off) sends the dispatcher's voice encrypted.
	PrivacyKeys          map[uint8][5]byte
	EnhancedPrivacyTxKey uint8
}

type channel struct {
	spec     ChannelSpec
	idx      int
	state    string // idle | rx | tx | hang
	owner    string
	hangEnd  time.Time
	call     *activeCall
	lastRx   time.Time
	rssi     *float64
	ber      *float64
	data     *dataRx
	txActive *pttSession
	pending  []Burst    // queued outbound bursts while busy (data)
	probe    *lateProbe // RF late entry held back until confirmed (lateentry.go)
	lastCall *model.Call
}

// Engine is the dispatch core.
type Engine struct {
	cfg     Config
	st      *store.Store
	voc     *vocoder.Pool
	log     *slog.Logger
	mu      sync.Mutex
	chans   map[string]*channel
	order   []string
	nextIdx int
	// noiseBursts counts unconfirmed late entries dropped as noise.
	noiseBursts int

	subsMu sync.Mutex
	subs   map[chan model.Event]bool

	audio *audioHub

	emerg    map[uint32]*model.Emergency // active by radio
	bms      map[uint32]*bmsState
	arsSeen  map[uint32]time.Time
	dataSeen map[string]time.Time
	dataMem  map[string]*dataMemory // good blocks of confirmed packets awaiting a retry
	msgs     map[string]*outMessage
	cmds     map[string]*pendingCmd
	monitors map[monitorPair]time.Time // radios asked to open their microphone, until when
	tmsSeq   uint8
	lrrpSeq  uint32
	started  time.Time
	stop     chan struct{}
}

// New creates an engine.
func New(cfg Config, st *store.Store, voc *vocoder.Pool, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	if cfg.HangTime == 0 {
		cfg.HangTime = 3 * time.Second
	}
	if cfg.PTTTimeout == 0 {
		cfg.PTTTimeout = 120 * time.Second
	}
	if cfg.DataPreambles == 0 {
		cfg.DataPreambles = 6
	}
	e := &Engine{cfg: cfg, st: st, voc: voc, log: log, chans: map[string]*channel{},
		subs: map[chan model.Event]bool{}, emerg: map[uint32]*model.Emergency{},
		msgs: map[string]*outMessage{}, bms: map[uint32]*bmsState{}, arsSeen: map[uint32]time.Time{}, dataSeen: map[string]time.Time{}, dataMem: map[string]*dataMemory{}, cmds: map[string]*pendingCmd{}, started: time.Now(), stop: make(chan struct{})}
	e.audio = newAudioHub()
	if list, err := st.Emergencies(true); err == nil {
		for i := range list {
			em := list[i]
			e.emerg[em.Radio] = &em
		}
	}
	go e.ticker()
	return e
}

// Close stops background work.
func (e *Engine) Close() { close(e.stop) }

// SetConfig replaces the dispatch settings at runtime.
func (e *Engine) SetConfig(c Config) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c.HangTime == 0 {
		c.HangTime = 3 * time.Second
	}
	if c.PTTTimeout == 0 {
		c.PTTTimeout = 120 * time.Second
	}
	if c.DataPreambles == 0 {
		c.DataPreambles = 6
	}
	e.cfg = c
}

// Config returns the dispatch settings.
func (e *Engine) Config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Store exposes the database.
func (e *Engine) Store() *store.Store { return e.st }

// Vocoder exposes the vocoder pool.
func (e *Engine) Vocoder() *vocoder.Pool { return e.voc }

// Started is the engine start time.
func (e *Engine) Started() time.Time { return e.started }

// AddChannel registers a channel. Re-adding an ID updates its spec.
func (e *Engine) AddChannel(s ChannelSpec) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c, ok := e.chans[s.ID]; ok {
		c.spec = s
		return
	}
	c := &channel{spec: s, idx: e.nextIdx, state: "idle"}
	e.nextIdx++
	e.chans[s.ID] = c
	e.order = append(e.order, s.ID)
	e.emitLocked("channel", e.channelView(c))
}

// RemoveChannel drops a channel.
func (e *Engine) RemoveChannel(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.chans[id]
	if !ok {
		return
	}
	if c.call != nil {
		e.endCallLocked(c, time.Now())
	}
	delete(e.chans, id)
	for i, v := range e.order {
		if v == id {
			e.order = append(e.order[:i], e.order[i+1:]...)
			break
		}
	}
}

// ChannelIDByIdx maps the audio index to a channel ID.
func (e *Engine) ChannelIDByIdx(idx int) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, c := range e.chans {
		if c.idx == idx {
			return id, true
		}
	}
	return "", false
}

// Channels returns a snapshot of all channels.
func (e *Engine) Channels() []model.Channel {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]model.Channel, 0, len(e.order))
	for _, id := range e.order {
		out = append(out, e.channelView(e.chans[id]))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Idx < out[j].Idx })
	return out
}

func (e *Engine) channelView(c *channel) model.Channel {
	v := model.Channel{ID: c.spec.ID, Idx: c.idx, Name: c.spec.Name, Node: c.spec.Node, Slot: c.spec.Slot,
		State: c.state, Owner: c.owner, RSSI: c.rssi, BER: c.ber, Online: true}
	if c.spec.Online != nil {
		v.Online = c.spec.Online()
	}
	if c.call != nil {
		v.Call = &model.CallInfo{CallID: c.call.rec.ID, Src: c.call.rec.Src, SrcCallsign: c.call.rec.SrcCallsign,
			Dst: c.call.rec.Dst, Type: c.call.rec.Type, Emergency: c.call.rec.Emergency, Start: c.call.rec.Start,
			TalkerAlias: c.call.rec.TalkerAlias, Restricted: c.call.rec.Restricted}
	}
	return v
}

// ---- events ----

// Subscribe returns an event stream; call Unsubscribe when done.
func (e *Engine) Subscribe() chan model.Event {
	ch := make(chan model.Event, 256)
	e.subsMu.Lock()
	e.subs[ch] = true
	e.subsMu.Unlock()
	return ch
}

// Unsubscribe stops an event stream.
func (e *Engine) Unsubscribe(ch chan model.Event) {
	e.subsMu.Lock()
	if e.subs[ch] {
		delete(e.subs, ch)
		close(ch)
	}
	e.subsMu.Unlock()
}

// Emit broadcasts an event (safe to call without the engine lock).
func (e *Engine) Emit(typ string, data any) {
	e.subsMu.Lock()
	defer e.subsMu.Unlock()
	for ch := range e.subs {
		select {
		case ch <- model.Event{Type: typ, Data: data}:
		default: // slow consumer: drop
		}
	}
}

func (e *Engine) emitLocked(typ string, data any) { e.Emit(typ, data) }

// ---- housekeeping ----

func (e *Engine) ticker() {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-e.stop:
			return
		case now := <-t.C:
			e.tick(now)
		case <-prune.C:
			if r := e.Config().RecordRetention; r > 0 {
				if n := e.st.PruneRecordings(time.Now().Add(-r)); n > 0 {
					e.log.Info("pruned recordings", "count", n)
				}
			}
		}
	}
}

func (e *Engine) tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.chans {
		if c.call != nil && now.Sub(c.call.last) > 700*time.Millisecond && c.state == "rx" {
			e.endCallLocked(c, c.call.last)
		}
		// A burst went missing, but blocks kept from earlier attempts
		// complete the packet: answer once the radio has stopped sending.
		if d := c.data; d != nil && len(d.blocks) > 0 && now.Sub(d.last) > 200*time.Millisecond && e.dataCompleteLocked(d) {
			e.finishDataLocked(c, d, now)
		}
		if c.data != nil && now.Sub(c.data.started) > 5*time.Second {
			e.dataAbandonLocked(c.data, "timeout")
			c.data = nil
		}
		if c.probe != nil && now.Sub(c.probe.last) > 700*time.Millisecond {
			e.dropProbeLocked(c)
		}
		if c.state == "rx" && c.call == nil && now.Sub(c.lastRx) > 700*time.Millisecond {
			e.toHangLocked(c, "", now)
		}
		if c.state == "hang" && now.After(c.hangEnd) {
			c.state, c.owner = "idle", ""
			e.emitLocked("channel", e.channelView(c))
		}
		if len(c.pending) > 0 && dataMayGo(c) && !e.radioBusyLocked(c) {
			e.flushPendingLocked(c)
		}
	}
	e.tickMessagesLocked(now)
	e.tickCommandsLocked(now)
	e.tickBatteryLocked(now)
	e.tickPresenceLocked(now)
}

func (e *Engine) toHangLocked(c *channel, owner string, now time.Time) {
	c.state = "hang"
	c.owner = owner
	c.hangEnd = now.Add(e.cfg.HangTime)
	e.emitLocked("channel", e.channelView(c))
}

// lookupName resolves a callsign for a DMR ID from the directory.
func (e *Engine) lookupName(id uint32) (callsign, name string) {
	if sub, ok := e.st.Subscriber(id); ok {
		return sub.Callsign, sub.Name
	}
	return "", ""
}

func (e *Engine) tgName(id uint32) string {
	for _, tg := range e.cfg.Talkgroups {
		if tg.ID == id {
			return tg.Name
		}
	}
	return ""
}

func (e *Engine) touchSubscriber(id uint32, channel string, at time.Time) {
	if id == 0 || id == e.cfg.DispatcherID {
		return
	}
	e.st.Seen(id, channel, at)
}

func (e *Engine) emitSubscriber(id uint32) {
	if sub, ok := e.st.Subscriber(id); ok {
		e.emitLocked("subscriber", sub)
	}
}

// NoiseBursts reports how many unconfirmed RF late entries (false voice
// sync on noise) were dropped since start.
func (e *Engine) NoiseBursts() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.noiseBursts
}
