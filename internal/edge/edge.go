package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/homebrew"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/mqtt"
	"sixtopia.net/mmdvm-dmr/internal/pair"
	"sixtopia.net/mmdvm-dmr/internal/sysutil"
)

// Node is the running edge node.
type Node struct {
	cfgPath string
	dataDir string
	version string
	log     *slog.Logger
	ring    *sysutil.Ring
	eng     *engine.Engine

	mu     sync.Mutex
	cfg    Config
	modem  atomic.Pointer[mmdvm.Modem]
	uplink *homebrew.Client
	cancel context.CancelFunc // stops modem + uplink session goroutines
	root   context.Context

	trackers [3]*slotTracker
	netGate  [3]netGate      // per slot: network stream admitted to RF
	rxDirect [3]atomic.Bool  // radios on this slot use direct-mode sync (learned)
	slotWarn atomic.Value    // string: firmware cannot serve the configured slots
	unusedAt [3]atomic.Int64 // last log of traffic on a slot that is not enabled
	stats    modemStats      // live receive statistics (modemstats.go)
	paging   pager           // POCSAG pages (paging.go)
	wifi     *wifiManager
	restart  func()
	tune     autoTune // guarded by mu

	pairClient *http.Client // for PairWithHub, nil = default
}

type netGate struct {
	stream  uint32
	allowed bool
	last    time.Time
}

// New creates the node; Start begins operation.
func New(cfgPath, dataDir, version string, eng *engine.Engine, cfg Config, log *slog.Logger, ring *sysutil.Ring, restart func()) *Node {
	n := &Node{cfgPath: cfgPath, dataDir: dataDir, version: version, log: log, ring: ring, eng: eng, cfg: cfg, restart: restart}
	for i := range n.trackers {
		n.trackers[i] = &slotTracker{slot: uint8(i)}
	}
	key, err := loadAPKey(dataDir)
	if err != nil {
		log.Error("access point key", "err", err)
	}
	apKey = key
	n.wifi = newWifiManager(log)
	return n
}

// EngineConfig derives dispatch settings from the edge config.
func EngineConfig(c Config) engine.Config {
	id := c.Dispatch.DispatcherID
	if id == 0 {
		id = c.Node.DMRID % 100000000
		if id > 0xFFFFFF {
			id /= 100 // strip a 2-digit ESSID suffix
		}
	}
	return engine.Config{DispatcherID: id, HangTime: time.Duration(c.Dispatch.HangTimeMs) * time.Millisecond,
		PTTTimeout: time.Duration(c.Dispatch.PTTTimeoutSec) * time.Second, ARSEnabled: c.Dispatch.ARSEnabled,
		LocatePeriod:  time.Duration(c.Dispatch.LocatePeriodSec) * time.Second,
		BatteryPoll:   time.Duration(c.Dispatch.BatteryPollMin) * time.Minute,
		DataPreambles: c.Dispatch.DataPreambleMs / 60, EmergencyAutoAck: c.Dispatch.EmergencyAutoAck,
		RemoteMonitorFrame: c.Dispatch.RemoteMonitorFrame,
		RecordRetention:    time.Duration(c.Dispatch.RetentionDays) * 24 * time.Hour, Talkgroups: c.Dispatch.Talkgroups,
		BasicPrivacyKey: uint8(c.Dispatch.BasicPrivacyKey), BasicPrivacyTX: c.Dispatch.BasicPrivacyTX,
		PrivacyKeys: epKeys(c.Dispatch.PrivacyKeys), EnhancedPrivacyTxKey: uint8(c.Dispatch.EnhancedPrivacyTxKey)}
}

func (n *Node) slots() []uint8 { return modemSlots(n.cfg.Modem) }

// modemSlots lists the timeslots the board runs (see ModemCfg.Slots).
func modemSlots(m ModemCfg) []uint8 {
	if m.Duplex {
		return []uint8{1, 2}
	}
	switch m.Slots {
	case "1":
		return []uint8{1}
	case "both":
		return []uint8{1, 2}
	}
	return []uint8{2}
}

func hasSlot(m ModemCfg, slot uint8) bool {
	for _, s := range modemSlots(m) {
		if s == slot {
			return true
		}
	}
	return false
}

func chanID(slot uint8) string { return fmt.Sprintf("edge:%d", slot) }

// Start opens the modem and uplink and runs until ctx ends.
func (n *Node) Start(ctx context.Context) {
	n.mu.Lock()
	n.root = ctx
	n.mu.Unlock()
	go n.wifi.run(ctx, func() WifiCfg { n.mu.Lock(); defer n.mu.Unlock(); return n.cfg.Wifi })
	n.mu.Lock()
	n.wifi.apply(n.cfg.Wifi)
	n.mu.Unlock()
	n.startRadio(ctx)
	go n.hardware(ctx)
	go n.autoTuneLoop(ctx)
}

func (n *Node) startRadio(parent context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cancel != nil {
		n.cancel()
	}
	ctx, cancel := context.WithCancel(parent)
	n.cancel = cancel
	cfg := n.cfg
	for _, s := range []uint8{1, 2} {
		n.eng.RemoveChannel(chanID(s))
	}
	radio := ""
	if !cfg.Modem.Duplex && len(n.slots()) > 1 {
		radio = "hat" // both slots on one simplex transmitter
	}
	for _, s := range n.slots() {
		slot := s
		n.eng.AddChannel(engine.ChannelSpec{ID: chanID(slot), Name: fmt.Sprintf("RF TS%d", slot), Node: cfg.Node.Callsign,
			Slot: slot, CC: cfg.Modem.ColorCode, Send: func(b engine.Burst) error { return n.transmit(slot, b) },
			Online: func() bool { m := n.modem.Load(); return m != nil && m.Status().Online }, Radio: radio})
	}
	go n.modemLoop(ctx, cfg)
	n.eng.RemoveChannel(analogChannel)
	if cfg.Analog.Enabled {
		n.startAnalog(ctx, cfg.Analog)
	}
	if cfg.Uplink.Enabled {
		cl := homebrew.NewClient(homebrew.ClientConfig{
			Address: fmt.Sprintf("%s:%d", cfg.Uplink.Address, cfg.Uplink.Port), ID: cfg.Node.DMRID,
			Password: cfg.Uplink.Password, Options: cfg.Uplink.Options,
			Peer: homebrew.PeerConfig{Callsign: cfg.Node.Callsign, RXFreq: cfg.Modem.RXFrequency, TXFreq: cfg.Modem.TXFrequency,
				Power: 1, ColorCode: cfg.Modem.ColorCode, Latitude: cfg.Node.Latitude, Longitude: cfg.Node.Longitude,
				Location: cfg.Node.Location, Description: cfg.Node.Description, Slots: map[bool]byte{true: '3', false: '4'}[cfg.Modem.Duplex],
				URL: "", SoftwareID: "dmr-edge-" + n.version, PackageID: "dmr-edge"},
		}, n.log)
		n.uplink = cl
		go cl.Run(ctx)
		go n.uplinkLoop(ctx, cl, cfg.Modem)
	} else {
		n.uplink = nil
	}
}

func (n *Node) modemLoop(ctx context.Context, cfg Config) {
	// Start the hat from a clean reset: after a power cycle its MCU may not
	// answer until reset (see modemreset.go).
	n.resetModem(cfg.Modem)
	for ctx.Err() == nil {
		mc := mmdvm.Config{Port: cfg.Modem.Port, Speed: cfg.Modem.Speed,
			RXFreq: uint32(int(cfg.Modem.RXFrequency) + cfg.Modem.RXOffset), TXFreq: uint32(int(cfg.Modem.TXFrequency) + cfg.Modem.TXOffset),
			RFLevel: cfg.Modem.RFLevel, RXLevel: cfg.Modem.RXLevel, TXLevel: cfg.Modem.TXLevel, ColorCode: cfg.Modem.ColorCode,
			Duplex: cfg.Modem.Duplex, RXInvert: cfg.Modem.RXInvert, TXInvert: cfg.Modem.TXInvert, PTTInvert: cfg.Modem.PTTInvert,
			TXDelayMs: cfg.Modem.TXDelay, POCSAG: cfg.Modem.POCSAG}
		if f := defaultPagingFreq(cfg); f != 0 {
			mc.POCSAGFreq = uint32(int(f) + cfg.Modem.TXOffset)
		}
		m, err := mmdvm.Open(mc, n.log)
		if err != nil {
			n.log.Error("modem", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
			n.resetModem(cfg.Modem)
			continue
		}
		n.modem.Store(m)
		n.readModem(ctx, m, cfg.Modem)
		n.modem.Store(nil)
		m.Close()
		if ctx.Err() == nil {
			n.resetModem(cfg.Modem)
		}
	}
}

func (n *Node) readModem(ctx context.Context, m *mmdvm.Modem, mc ModemCfg) {
	n.checkSlotFirmware(m, mc)
	watch := time.NewTicker(5 * time.Second)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-watch.C:
			if !m.Status().Online {
				n.log.Warn("modem stopped answering, reopening")
				return
			}
		case f := <-m.RX():
			slot := f.Slot
			if slot != 1 && slot != 2 {
				continue
			}
			n.stats.add(f)
			if !hasSlot(mc, slot) {
				n.unusedSlot(slot)
				continue
			}
			ch := chanID(slot)
			if f.Lost {
				continue // engine times the call out
			}
			b, ok := n.trackers[slot].convert(f, ch)
			if !ok {
				continue
			}
			// Learn only from data bursts: the hat checks their colour code,
			// while voice sync can be a false match on noise.
			if d, ok := isDirectSync(f.Burst[:]); ok && b.DT != dmr.DTVoice && b.DT != dmr.DTVoiceSync && n.rxDirect[slot].Load() != d {
				n.rxDirect[slot].Store(d)
				n.log.Info("radios on slot use sync", "slot", slot, "direct", d)
			}
			n.eng.Observe(b)
			n.forwardUp(b, slot)
		}
	}
}

// forwardUp sends RF traffic to the hub.
func (n *Node) forwardUp(b engine.Burst, slot uint8) {
	n.mu.Lock()
	cl := n.uplink
	n.mu.Unlock()
	if cl == nil {
		return
	}
	p := homebrew.Packet{Src: b.Src, Dst: b.Dst, Slot: slot, Private: b.Private, StreamID: b.StreamID, Burst: b.Data}
	switch b.DT {
	case dmr.DTVoiceSync:
		p.FrameType = homebrew.FrameVoiceSync
	case dmr.DTVoice:
		p.FrameType, p.DTypeVSeq = homebrew.FrameVoice, b.VSeq
	default:
		p.FrameType, p.DTypeVSeq = homebrew.FrameDataSync, uint8(b.DT)
	}
	_ = cl.Send(p)
}

// transmit puts a burst on air (and mirrors dispatcher traffic to the hub).
func (n *Node) transmit(slot uint8, b engine.Burst) error {
	m := n.modem.Load()
	n.mu.Lock()
	duplex := n.cfg.Modem.Duplex
	mode := n.cfg.Modem.TXSync
	n.mu.Unlock()
	if m == nil {
		return errors.New("modem offline")
	}
	// Slot 1 on a simplex board only exists in direct mode.
	direct := mode == "direct" || (mode == "auto" || mode == "") && n.rxDirect[slot].Load() || !duplex && slot == 1
	fixSync(&b, duplex, direct, slot)
	if duplex && b.DT == dmr.DTVoiceLCHeader {
		_ = m.StartTX(true)
	}
	hw := slot
	if !duplex {
		hw = 2 // a simplex hat has one transmitter (DMO, fed as slot 2); the sync says the slot
	}
	err := m.Write(hw, controlFor(b), b.Data[:])
	if b.Origin == "dispatcher" {
		n.forwardUp(b, slot)
	}
	return err
}

// uplinkLoop takes hub traffic and transmits it on RF when the slot is free.
func (n *Node) uplinkLoop(ctx context.Context, cl *homebrew.Client, mc ModemCfg) {
	slots := modemSlots(mc)
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-cl.RX():
			slot := p.Slot
			if !hasSlot(mc, slot) {
				slot = slots[len(slots)-1] // simplex: network traffic goes to the configured slot
			}
			b := engine.Burst{Channel: chanID(slot), Src: p.Src, Dst: p.Dst, Private: p.Private, StreamID: p.StreamID,
				Data: p.Burst, Origin: "network", At: time.Now()}
			switch p.FrameType {
			case homebrew.FrameVoiceSync:
				b.DT = dmr.DTVoiceSync
			case homebrew.FrameVoice:
				b.DT, b.VSeq = dmr.DTVoice, p.DTypeVSeq
			default:
				b.DT = dmr.DataType(p.DTypeVSeq)
			}
			g := &n.netGate[slot]
			if g.stream != p.StreamID || time.Since(g.last) > 2*time.Second {
				g.stream = p.StreamID
				g.allowed = !n.eng.Busy(chanID(slot), "")
				if !g.allowed {
					n.log.Info("network stream dropped, RF slot busy", "slot", slot, "src", p.Src)
				}
			}
			g.last = time.Now()
			if !g.allowed {
				continue
			}
			n.eng.Observe(b)
			_ = n.transmit(slot, b)
		}
	}
}

// ---- web.Node ----

func (n *Node) Mode() string { return "edge" }

func (n *Node) Name() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cfg.Node.Callsign != "" {
		return n.cfg.Node.Name + " (" + n.cfg.Node.Callsign + ")"
	}
	return n.cfg.Node.Name
}

func (n *Node) Features() map[string]bool {
	n.mu.Lock()
	pocsag := n.cfg.Modem.POCSAG
	n.mu.Unlock()
	return map[string]bool{"vocoder": n.eng.Vocoder().Available(), "wifi": true, "rf": true, "peers": false, "uplink": true, "pocsag": pocsag}
}

func (n *Node) PublicDashboard() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Web.PublicDashboard
}

func (n *Node) GetConfig() any {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.cfg
	if c.Wifi.Networks == nil {
		c.Wifi.Networks = []WifiNet{}
	}
	if c.Dispatch.Talkgroups == nil {
		c.Dispatch.Talkgroups = []model.Talkgroup{}
	}
	if c.ModemProfiles == nil {
		c.ModemProfiles = []ModemProfile{}
	}
	return maskPrivacyKeys(c)
}

// PutConfig validates, saves and applies a new configuration.
func (n *Node) PutConfig(raw json.RawMessage) (any, bool, error) {
	n.mu.Lock()
	prevKeys := n.cfg
	n.mu.Unlock()
	var next Config
	if err := sysutil.MergeJSON(prevKeys, raw, &next); err != nil {
		return nil, false, err
	}
	keepPrivacyKeys(&prevKeys, &next)
	if err := next.Validate(); err != nil {
		return nil, false, err
	}
	if err := SaveConfig(n.cfgPath, next); err != nil {
		return nil, false, err
	}
	n.mu.Lock()
	prev := n.cfg
	n.cfg = next
	n.mu.Unlock()
	n.eng.SetConfig(EngineConfig(next))
	if !jsonEqual(prev.Wifi, next.Wifi) {
		go n.wifi.apply(next.Wifi)
	}
	radioChanged := !jsonEqual(radioPart(prev.Modem), radioPart(next.Modem)) || !jsonEqual(prev.Uplink, next.Uplink) ||
		!jsonEqual(prev.Node, next.Node) || !jsonEqual(prev.Analog, next.Analog)
	if radioChanged {
		n.mu.Lock()
		root := n.root
		n.mu.Unlock()
		n.startRadio(root)
	}
	restart := !jsonEqual(prev.Display, next.Display) || !jsonEqual(prev.LEDs, next.LEDs)
	return maskPrivacyKeys(next), restart, nil
}

// ApplyModemProfile switches the modem to the RF settings of a saved
// profile and restarts the radio. Hardware fields stay as configured.
func (n *Node) ApplyModemProfile(name string) error {
	n.mu.Lock()
	next := n.cfg
	n.mu.Unlock()
	for _, p := range next.ModemProfiles {
		if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(name)) {
			next.Modem = next.Modem.WithRF(p.Modem)
			b, _ := json.Marshal(next)
			if _, _, err := n.PutConfig(b); err != nil {
				return err
			}
			n.log.Info("modem profile applied", "profile", p.Name)
			return nil
		}
	}
	return fmt.Errorf("no modem profile %q", name)
}

// radioPart is the modem configuration without settings that apply
// without a modem restart.
func radioPart(m ModemCfg) ModemCfg {
	m.AutoTune, m.AutoTuneTX = false, false
	return m
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func (n *Node) Talkgroups() []model.Talkgroup {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cfg.Dispatch.Talkgroups == nil {
		return []model.Talkgroup{}
	}
	return n.cfg.Dispatch.Talkgroups
}

func (n *Node) SetTalkgroups(t []model.Talkgroup) error {
	n.mu.Lock()
	next := n.cfg
	n.mu.Unlock()
	next.Dispatch.Talkgroups = t
	b, _ := json.Marshal(next)
	_, _, err := n.PutConfig(b)
	return err
}

func (n *Node) Peers() []model.Peer {
	n.mu.Lock()
	cl := n.uplink
	cfg := n.cfg
	n.mu.Unlock()
	if cl == nil {
		return []model.Peer{}
	}
	st, since, pong := cl.State()
	p := model.Peer{ID: cfg.Node.DMRID, Callsign: "hub", Address: fmt.Sprintf("%s:%d", cfg.Uplink.Address, cfg.Uplink.Port),
		Online: st == homebrew.StateConnected, Software: st.String()}
	if !since.IsZero() {
		p.ConnectedSince = &since
		p.LastPing = &pong
	}
	return []model.Peer{p}
}

func (n *Node) System() map[string]any {
	s := sysutil.Stats(n.dataDir, n.version)
	if m := n.modem.Load(); m != nil {
		ms := m.Status()
		s["modem"] = map[string]any{"online": ms.Online, "description": ms.Description, "protocol": ms.Protocol,
			"tx": ms.TX, "faults": ms.Faults, "slot1": slotOneFirmware(ms.Description)}
		if w, _ := n.slotWarn.Load().(string); w != "" {
			s["modem"].(map[string]any)["warning"] = w
		}
	} else {
		s["modem"] = map[string]any{"online": false}
	}
	busy, idle, max := n.eng.Vocoder().Stats()
	s["vocoder"] = map[string]any{"available": n.eng.Vocoder().Available(), "busy": busy, "idle": idle, "max": max}
	return s
}

func (n *Node) Reboot() error {
	go func() { time.Sleep(time.Second); _ = exec.Command("systemctl", "reboot").Run() }()
	return nil
}

func (n *Node) Restart() error {
	go func() { time.Sleep(500 * time.Millisecond); n.restart() }()
	return nil
}

func (n *Node) WifiScan() ([]map[string]any, error) { return n.wifi.scan() }
func (n *Node) WifiStatus() map[string]any          { return n.wifi.status() }
func (n *Node) Log(lines int) []string              { return n.ring.Tail(lines) }

// Healthy is used for the systemd watchdog.
func (n *Node) Healthy() bool { return true }

// UplinkConnected reports the hub link state.
func (n *Node) UplinkConnected() (enabled, connected bool) {
	n.mu.Lock()
	cl := n.uplink
	n.mu.Unlock()
	if cl == nil {
		return false, false
	}
	st, _, _ := cl.State()
	return true, st == homebrew.StateConnected
}

// AnnounceConfig returns the announcement settings.
func (n *Node) AnnounceConfig() announce.Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Announce
}

// MQTTConfig returns the MQTT settings.
func (n *Node) MQTTConfig() mqtt.Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.MQTT
}

// HomeTalkgroup is the talkgroup consoles return to after a call.
func (n *Node) HomeTalkgroup() (tg uint32, afterSec int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Dispatch.HomeTalkgroup, n.cfg.Dispatch.HomeReturnSec
}

// Callsign returns the node callsign.
func (n *Node) Callsign() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Node.Callsign
}

// DataDir returns the data directory.
func (n *Node) DataDir() string { return n.dataDir }

// ProvisionPath is where the first-boot service drops the provisioning file.
func ProvisionPath(dataDir string) string { return filepath.Join(dataDir, "provision.json") }

// FileExists is a small helper for main.
func FileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// PairWithHub sends a pairing code to a hub, saves the connection settings the
// hub answers with and connects.
func (n *Node) PairWithHub(ctx context.Context, address, code string) (string, any, error) {
	n.mu.Lock()
	node := n.cfg.Node
	n.mu.Unlock()
	if node.DMRID == 0 {
		return "", nil, errors.New("enter the DMR ID of this hotspot and save it first")
	}
	rep, err := pair.Ask(ctx, n.pairClient, address, pair.Request{Code: code, ID: node.DMRID, Callsign: node.Callsign})
	if err != nil {
		return "", nil, err
	}
	b, _ := json.Marshal(map[string]any{"uplink": map[string]any{
		"enabled": true, "address": rep.Address, "port": rep.Port, "password": rep.Password}})
	if _, _, err := n.PutConfig(b); err != nil {
		return "", nil, err
	}
	n.log.Info("paired with hub", "hub", rep.Name, "address", rep.Address, "port", rep.Port)
	n.mu.Lock()
	defer n.mu.Unlock()
	return rep.Name, n.cfg.Uplink, nil
}
