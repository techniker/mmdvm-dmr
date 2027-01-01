// Package hub is the central node: a Homebrew master for many hotspots
// (dmr-edge or any MMDVMHost/Pi-Star/WPSD hotspot) with routing between
// them and dispatch on every hotspot slot.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/homebrew"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/mqtt"
	"sixtopia.net/mmdvm-dmr/internal/pair"
	"sixtopia.net/mmdvm-dmr/internal/sysutil"
)

type PeerCfg struct {
	ID       uint32 `json:"id"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

// Config is the hub configuration document (docs/api.md).
type Config struct {
	Node struct {
		Name         string `json:"name"`
		DispatcherID uint32 `json:"dispatcherId"`
	} `json:"node"`
	Homebrew struct {
		Listen   string `json:"listen"`
		Password string `json:"password"`
		// PublicAddress is what paired hotspots connect to, "host" or
		// "host:port"; empty = the address they used for pairing.
		PublicAddress string    `json:"publicAddress"`
		Peers         []PeerCfg `json:"peers"`
	} `json:"homebrew"`
	Dispatch struct {
		HangTimeMs       int  `json:"hangTimeMs"`
		PTTTimeoutSec    int  `json:"pttTimeoutSec"`
		ARSEnabled       bool `json:"arsEnabled"`
		LocatePeriodSec  int  `json:"locatePeriodSec"`
		BatteryPollMin   int  `json:"batteryPollMin"`
		DataPreambleMs   int  `json:"dataPreambleMs"`
		EmergencyAutoAck bool `json:"emergencyAutoAck"`
		// RemoteMonitorFrame: see engine.ParseCSBKTemplate.
		RemoteMonitorFrame string            `json:"remoteMonitorFrame"`
		RetentionDays      int               `json:"retentionDays"`
		HomeTalkgroup      uint32            `json:"homeTalkgroup"` // see edge.DispatchCfg
		HomeReturnSec      int               `json:"homeReturnSec"`
		Talkgroups         []model.Talkgroup `json:"talkgroups"`
		Bridge             bool              `json:"bridge"` // forward group calls between hotspots
	} `json:"dispatch"`
	Web struct {
		PublicDashboard bool `json:"publicDashboard"`
	} `json:"web"`
	Announce announce.Config `json:"announce"`
	MQTT     mqtt.Config     `json:"mqtt"`
}

// Defaults returns a usable starting config.
func Defaults() Config {
	var c Config
	c.Node.Name = "DMR Hub"
	c.Homebrew.Listen = ":62031"
	c.Dispatch.HangTimeMs = 3000
	c.Dispatch.PTTTimeoutSec = 120
	c.Dispatch.ARSEnabled = true
	c.Dispatch.RetentionDays = 90
	c.Dispatch.BatteryPollMin = 15
	c.Dispatch.DataPreambleMs = 360
	c.Dispatch.EmergencyAutoAck = true
	c.Dispatch.Bridge = true
	c.Web.PublicDashboard = true
	c.Announce = announce.Defaults()
	c.Dispatch.HomeReturnSec = 15
	c.MQTT = mqtt.Defaults()
	return c
}

// EngineConfig derives dispatch settings.
func EngineConfig(c Config) engine.Config {
	return engine.Config{DispatcherID: c.Node.DispatcherID, HangTime: time.Duration(c.Dispatch.HangTimeMs) * time.Millisecond,
		PTTTimeout: time.Duration(c.Dispatch.PTTTimeoutSec) * time.Second, ARSEnabled: c.Dispatch.ARSEnabled,
		LocatePeriod:  time.Duration(c.Dispatch.LocatePeriodSec) * time.Second,
		BatteryPoll:   time.Duration(c.Dispatch.BatteryPollMin) * time.Minute,
		DataPreambles: c.Dispatch.DataPreambleMs / 60, EmergencyAutoAck: c.Dispatch.EmergencyAutoAck,
		RemoteMonitorFrame: c.Dispatch.RemoteMonitorFrame,
		RecordRetention:    time.Duration(c.Dispatch.RetentionDays) * 24 * time.Hour, Talkgroups: c.Dispatch.Talkgroups}
}

// LoadConfig reads the config or returns defaults.
func LoadConfig(path string) (Config, error) {
	c := Defaults()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// Node is the running hub.
type Node struct {
	cfgPath, dataDir, version string
	log                       *slog.Logger
	ring                      *sysutil.Ring
	eng                       *engine.Engine
	srv                       *homebrew.Server
	restart                   func()

	saveMu sync.Mutex // held while the config is changed

	mu    sync.Mutex
	cfg   Config
	gates map[string]*gate // per destination channel: admitted stream
	names map[uint32]string
}

type gate struct {
	stream  uint32
	allowed bool
	last    time.Time
}

// New creates the hub node.
func New(cfgPath, dataDir, version string, eng *engine.Engine, cfg Config, log *slog.Logger, ring *sysutil.Ring, restart func()) *Node {
	return &Node{cfgPath: cfgPath, dataDir: dataDir, version: version, log: log, ring: ring, eng: eng, cfg: cfg,
		gates: map[string]*gate{}, names: map[uint32]string{}, restart: restart}
}

func (n *Node) auth(id uint32) (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, p := range n.cfg.Homebrew.Peers {
		if p.ID == id {
			if p.Password != "" {
				return p.Password, true
			}
			return n.cfg.Homebrew.Password, n.cfg.Homebrew.Password != ""
		}
	}
	// Unlisted peers are accepted with the shared password, if one is set.
	return n.cfg.Homebrew.Password, n.cfg.Homebrew.Password != ""
}

func peerChan(id uint32, slot uint8) string { return fmt.Sprintf("p%d:%d", id, slot) }

// AllChannel transmits on every online hotspot at once.
const AllChannel = "all:2"

// Start runs the Homebrew master until ctx ends.
func (n *Node) Start(ctx context.Context) error {
	n.mu.Lock()
	listen := n.cfg.Homebrew.Listen
	n.mu.Unlock()
	srv, err := homebrew.Listen(listen, n.auth, n.log)
	if err != nil {
		return err
	}
	n.srv = srv
	n.eng.AddChannel(engine.ChannelSpec{ID: AllChannel, Name: "All hotspots", Node: "hub", Slot: 2,
		Send: n.sendAll, Online: func() bool { return n.onlineCount() > 0 }})
	go func() {
		if err := srv.Run(ctx); err != nil {
			n.log.Error("homebrew server", "err", err)
		}
	}()
	go n.loop(ctx)
	return nil
}

func (n *Node) onlineCount() int {
	c := 0
	for _, p := range n.srv.Peers() {
		if p.Online {
			c++
		}
	}
	return c
}

func peerSlots(p homebrew.PeerInfo) []uint8 {
	switch p.Config.Slots {
	case '1':
		return []uint8{1}
	case '3':
		return []uint8{1, 2}
	}
	return []uint8{2}
}

func (n *Node) peerName(p homebrew.PeerInfo) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, pc := range n.cfg.Homebrew.Peers {
		if pc.ID == p.ID && pc.Name != "" {
			return pc.Name
		}
	}
	if p.Config.Callsign != "" {
		return p.Config.Callsign
	}
	return fmt.Sprint(p.ID)
}

func (n *Node) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-n.srv.Events():
			p := ev.Peer
			for _, s := range []uint8{1, 2} {
				id := peerChan(p.ID, s)
				if !ev.Online {
					continue
				}
				has := false
				for _, ps := range peerSlots(p) {
					has = has || ps == s
				}
				if !has {
					n.eng.RemoveChannel(id)
					continue
				}
				peerID, slot := p.ID, s
				n.eng.AddChannel(engine.ChannelSpec{ID: id, Name: fmt.Sprintf("%s TS%d", n.peerName(p), s), Node: n.peerName(p),
					Slot: s, CC: p.Config.ColorCode,
					Send:   func(b engine.Burst) error { return n.sendPeer(peerID, slot, b) },
					Online: func() bool { return n.peerOnline(peerID) }})
			}
			n.eng.Emit("peer", n.peerModel(p))
		case pk := <-n.srv.RX():
			n.route(pk)
		}
	}
}

func (n *Node) peerOnline(id uint32) bool {
	for _, p := range n.srv.Peers() {
		if p.ID == id {
			return p.Online
		}
	}
	return false
}

func toBurst(p homebrew.Packet, ch string) engine.Burst {
	b := engine.Burst{Channel: ch, Src: p.Src, Dst: p.Dst, Private: p.Private, StreamID: p.StreamID, Data: p.Burst,
		Origin: "network", At: time.Now()}
	if p.BER > 0 {
		b.BER = float64(p.BER)
	}
	if p.RSSI > 0 {
		b.RSSI = -float64(p.RSSI)
	}
	switch p.FrameType {
	case homebrew.FrameVoiceSync:
		b.DT = dmr.DTVoiceSync
	case homebrew.FrameVoice:
		b.DT, b.VSeq = dmr.DTVoice, p.DTypeVSeq
	default:
		b.DT = dmr.DataType(p.DTypeVSeq)
	}
	return b
}

func fromBurst(b engine.Burst, slot uint8) homebrew.Packet {
	p := homebrew.Packet{Src: b.Src, Dst: b.Dst, Slot: slot, Private: b.Private, StreamID: b.StreamID, Burst: b.Data}
	switch b.DT {
	case dmr.DTVoiceSync:
		p.FrameType = homebrew.FrameVoiceSync
	case dmr.DTVoice:
		p.FrameType, p.DTypeVSeq = homebrew.FrameVoice, b.VSeq
	default:
		p.FrameType, p.DTypeVSeq = homebrew.FrameDataSync, uint8(b.DT)
	}
	return p
}

// route records traffic from a peer and bridges it to the other hotspots.
func (n *Node) route(p homebrew.Packet) {
	src := peerChan(p.PeerID, p.Slot)
	// The hotspot reports traffic of its own: stop bridging other streams into it.
	n.mu.Lock()
	if g := n.gates[src]; g != nil && g.stream != p.StreamID && time.Since(g.last) < 2*time.Second {
		g.allowed = false
	}
	n.mu.Unlock()
	n.eng.Observe(toBurst(p, src))

	n.mu.Lock()
	bridge := n.cfg.Dispatch.Bridge
	dispID := n.cfg.Node.DispatcherID
	n.mu.Unlock()
	if !bridge || (p.Private && p.Dst == dispID) {
		return // traffic addressed to the dispatcher stays here
	}
	var targets []homebrew.PeerInfo
	if p.Private {
		if sub, ok := n.eng.Store().Subscriber(p.Dst); ok && sub.LastChannel != "" {
			for _, pi := range n.srv.Peers() {
				if pi.Online && strings.HasPrefix(sub.LastChannel, fmt.Sprintf("p%d:", pi.ID)) && pi.ID != p.PeerID {
					targets = append(targets, pi)
				}
			}
		}
	}
	if len(targets) == 0 {
		for _, pi := range n.srv.Peers() {
			if pi.Online && pi.ID != p.PeerID {
				targets = append(targets, pi)
			}
		}
	}
	for _, pi := range targets {
		slots := peerSlots(pi)
		slot := slots[len(slots)-1]
		for _, s := range slots {
			if s == p.Slot {
				slot = s
			}
		}
		dst := peerChan(pi.ID, slot)
		if !n.admit(dst, p.StreamID) {
			continue
		}
		b := toBurst(p, dst)
		n.eng.Observe(b)
		_ = n.srv.Send(pi.ID, fromBurst(b, slot))
	}
}

// admit decides once per stream whether a destination slot is free.
func (n *Node) admit(ch string, stream uint32) bool {
	n.mu.Lock()
	g := n.gates[ch]
	if g == nil {
		g = &gate{}
		n.gates[ch] = g
	}
	fresh := g.stream != stream || time.Since(g.last) > 2*time.Second
	n.mu.Unlock()
	if fresh {
		allowed := !n.eng.Busy(ch, "")
		n.mu.Lock()
		g.stream, g.allowed = stream, allowed
		n.mu.Unlock()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	g.last = time.Now()
	return g.allowed
}

func (n *Node) sendPeer(id uint32, slot uint8, b engine.Burst) error {
	return n.srv.Send(id, fromBurst(b, slot))
}

// sendAll transmits a dispatcher burst on every free hotspot.
func (n *Node) sendAll(b engine.Burst) error {
	sent := 0
	for _, pi := range n.srv.Peers() {
		if !pi.Online {
			continue
		}
		slots := peerSlots(pi)
		slot := slots[len(slots)-1]
		dst := peerChan(pi.ID, slot)
		if !n.admit(dst, b.StreamID) {
			continue
		}
		bb := b
		bb.Channel = dst
		if n.srv.Send(pi.ID, fromBurst(bb, slot)) == nil {
			sent++
			n.eng.Observe(bb)
		}
	}
	if sent == 0 {
		return errors.New("no hotspot available")
	}
	return nil
}

func (n *Node) peerModel(p homebrew.PeerInfo) model.Peer {
	m := model.Peer{ID: p.ID, Callsign: p.Config.Callsign, Name: n.peerName(p), Address: p.Addr, Online: p.Online,
		RXFreq: p.Config.RXFreq, TXFreq: p.Config.TXFreq, Slots: string(p.Config.Slots), Software: p.Config.SoftwareID,
		Location: p.Config.Location, Lat: p.Config.Latitude, Lon: p.Config.Longitude}
	if !p.ConnectedAt.IsZero() {
		t, l := p.ConnectedAt, p.LastPing
		m.ConnectedSince, m.LastPing = &t, &l
	}
	return m
}

// ---- web.Node ----

func (n *Node) Mode() string { return "hub" }
func (n *Node) Name() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Node.Name
}
func (n *Node) Features() map[string]bool {
	return map[string]bool{"vocoder": n.eng.Vocoder().Available(), "wifi": false, "rf": false, "peers": true, "uplink": false}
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
	if c.Homebrew.Peers == nil {
		c.Homebrew.Peers = []PeerCfg{}
	}
	if c.Dispatch.Talkgroups == nil {
		c.Dispatch.Talkgroups = []model.Talkgroup{}
	}
	return c
}

func (n *Node) PutConfig(raw json.RawMessage) (any, bool, error) {
	n.saveMu.Lock()
	defer n.saveMu.Unlock()
	return n.putConfig(raw)
}

func (n *Node) putConfig(raw json.RawMessage) (any, bool, error) {
	n.mu.Lock()
	prev := n.cfg
	prevListen := prev.Homebrew.Listen
	n.mu.Unlock()
	var next Config
	if err := sysutil.MergeJSON(prev, raw, &next); err != nil {
		return nil, false, err
	}
	if next.Node.DispatcherID > 0xFFFFFF {
		return nil, false, errors.New("node.dispatcherId must be a 24-bit DMR ID")
	}
	if a := next.Homebrew.PublicAddress; a != "" {
		if _, _, err := pair.SplitAddress(a); err != nil {
			return nil, false, fmt.Errorf("homebrew.publicAddress: %w", err)
		}
	}
	if err := next.MQTT.Validate(); err != nil {
		return nil, false, err
	}
	if next.Dispatch.HomeTalkgroup > 0xFFFFFF || next.Dispatch.HomeReturnSec < 0 {
		return nil, false, errors.New("dispatch.homeTalkgroup must be a 24-bit ID and homeReturnSec not negative")
	}
	if f := next.Dispatch.RemoteMonitorFrame; f != "" {
		if _, err := engine.ParseCSBKTemplate(f); err != nil {
			return nil, false, fmt.Errorf("dispatch.remoteMonitorFrame: %w", err)
		}
	}
	b, _ := json.MarshalIndent(next, "", "  ")
	if err := sysutil.WriteFileAtomic(n.cfgPath, b, 0o600); err != nil {
		return nil, false, err
	}
	n.mu.Lock()
	n.cfg = next
	n.mu.Unlock()
	n.eng.SetConfig(EngineConfig(next))
	return next, next.Homebrew.Listen != prevListen, nil
}

func (n *Node) Peers() []model.Peer {
	out := []model.Peer{}
	if n.srv == nil {
		return out
	}
	for _, p := range n.srv.Peers() {
		out = append(out, n.peerModel(p))
	}
	return out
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
	n.saveMu.Lock()
	defer n.saveMu.Unlock()
	n.mu.Lock()
	next := n.cfg
	n.mu.Unlock()
	next.Dispatch.Talkgroups = t
	b, _ := json.Marshal(next)
	_, _, err := n.putConfig(b)
	return err
}

// AddHotspot puts a paired hotspot on the list with a new password. An ID that
// already has a password is refused, or whoever holds a code could take over
// the place of another hotspot.
func (n *Node) AddHotspot(id uint32, callsign string) (pair.Reply, pair.Paired, error) {
	var rep pair.Reply
	if id == 0 {
		return rep, pair.Paired{}, errors.New("the hotspot has no DMR ID")
	}
	n.saveMu.Lock()
	defer n.saveMu.Unlock()
	n.mu.Lock()
	hb := n.cfg.Homebrew
	name := n.cfg.Node.Name
	n.mu.Unlock()

	rep = pair.Reply{Name: name, Password: pair.NewPassword()}
	if hb.PublicAddress != "" {
		rep.Address, rep.Port, _ = pair.SplitAddress(hb.PublicAddress)
	}
	if rep.Port == 0 {
		_, p, err := net.SplitHostPort(hb.Listen)
		if err != nil {
			return rep, pair.Paired{}, fmt.Errorf("homebrew.listen: %w", err)
		}
		if rep.Port, err = strconv.Atoi(p); err != nil {
			return rep, pair.Paired{}, fmt.Errorf("homebrew.listen: %w", err)
		}
	}
	peer := PeerCfg{ID: id, Password: rep.Password, Name: cleanName(callsign)}
	peers := []PeerCfg{}
	for _, p := range hb.Peers {
		if p.ID != id {
			peers = append(peers, p)
			continue
		}
		if p.Password != "" {
			return rep, pair.Paired{}, fmt.Errorf("DMR ID %d is already paired; to pair it again, delete it from the list of the hub first", id)
		}
		if p.Name != "" {
			peer.Name = p.Name
		}
	}
	peers = append(peers, peer)
	b, _ := json.Marshal(map[string]any{"homebrew": map[string]any{"peers": peers}})
	if _, _, err := n.putConfig(b); err != nil {
		return rep, pair.Paired{}, err
	}
	n.log.Info("hotspot paired", "id", id, "name", peer.Name)
	return rep, pair.Paired{ID: id, Name: peer.Name}, nil
}

// cleanName makes the callsign a hotspot sent safe to store and show.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 32 {
		s = string(r[:32])
	}
	return strings.TrimSpace(s)
}

func (n *Node) System() map[string]any {
	s := sysutil.Stats(n.dataDir, n.version)
	busy, idle, max := n.eng.Vocoder().Stats()
	s["vocoder"] = map[string]any{"available": n.eng.Vocoder().Available(), "busy": busy, "idle": idle, "max": max}
	s["peersOnline"] = n.onlineCount()
	return s
}

func (n *Node) Reboot() error {
	return errors.New("reboot is not available on the hub; restart the container instead")
}
func (n *Node) Restart() error {
	go func() { time.Sleep(500 * time.Millisecond); n.restart() }()
	return nil
}
func (n *Node) WifiScan() ([]map[string]any, error) {
	return nil, errors.New("not available on the hub")
}
func (n *Node) WifiStatus() map[string]any { return map[string]any{} }
func (n *Node) Log(lines int) []string     { return n.ring.Tail(lines) }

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

// AnnounceConfig returns the announcement settings.
func (n *Node) AnnounceConfig() announce.Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Announce
}

// Callsign is the hub name for station identification.
func (n *Node) Callsign() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Node.Name
}
