package edge

import (
	"context"
	"errors"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/model"
)

// Automatic RX frequency tuning (see tuner.go for the search). Every received
// voice call reports its bit error rate; the tuner picks the next offset to
// try, and the hat is retuned live while the channel is quiet, so nothing
// is restarted and no call is cut. The best offset found is saved as
// modem.rxOffset; with modem.autoTuneTx the TX offset moves by the same
// amount (the hat's reference oscillator error is the same in both
// directions).

type autoTune struct {
	t       *tuner
	pending *int // offset to switch to once the channel is quiet
	err     string
}

func (n *Node) autoTuneLoop(ctx context.Context) {
	sub := n.eng.Subscribe()
	defer n.eng.Unsubscribe(sub)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-sub:
			if ev.Type != "call_end" {
				continue
			}
			if c, ok := ev.Data.(model.Call); ok && c.Origin == "rf" && c.BER != nil {
				n.tuneObserve(*c.BER, c.Frames)
			}
		case <-tick.C:
			n.tuneApply()
		}
	}
}

// liveOffset is the RX offset the hat runs with now.
func (n *Node) liveOffset(cfg ModemCfg) (int, bool) {
	m := n.modem.Load()
	if m == nil {
		return 0, false
	}
	return int(m.Config().RXFreq) - int(cfg.RXFrequency), true
}

func (n *Node) tuneObserve(ber float64, frames int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	cfg := n.cfg.Modem
	if !cfg.AutoTune {
		n.tune.t, n.tune.pending = nil, nil
		return
	}
	live, ok := n.liveOffset(cfg)
	if !ok {
		return
	}
	t := n.tune.t
	// Fresh start, or the offset was changed by hand since: begin there.
	if t == nil || (t.home != cfg.RXOffset && live == cfg.RXOffset) {
		t = newTuner(cfg.RXOffset)
		n.tune.t, n.tune.err = t, ""
		n.log.Info("auto-tune started", "rxOffset", cfg.RXOffset)
	}
	oldHome := t.home
	next, homeChanged := t.observe(live, ber, frames)
	n.tuneMovedLocked(oldHome, live, next, homeChanged)
}

// tuneMovedLocked saves a new best offset and queues the retune to next.
func (n *Node) tuneMovedLocked(oldHome, live, next int, homeChanged bool) {
	t := n.tune.t
	if homeChanged {
		n.cfg.Modem.RXOffset = t.home
		if n.cfg.Modem.AutoTuneTX {
			n.cfg.Modem.TXOffset += t.home - oldHome
		}
		if err := SaveConfig(n.cfgPath, n.cfg); err != nil {
			n.log.Warn("auto-tune: saving config", "err", err)
		}
		n.log.Info("auto-tune: better RX offset", "rxOffset", n.cfg.Modem.RXOffset, "txOffset", n.cfg.Modem.TXOffset)
	}
	if next != live || homeChanged {
		v := next
		n.tune.pending = &v
	}
	if t.state == "search" && next != live {
		n.log.Info("auto-tune: searching", "rxOffset", next, "step", t.searchIdx+1, "of", len(t.search))
	}
}

// tuneQuiet reports whether nothing is being received or sent.
func (n *Node) tuneQuiet(cfg ModemCfg) bool {
	for _, slot := range modemSlots(cfg) {
		if !n.eng.Quiet(chanID(slot), 1500*time.Millisecond) {
			return false
		}
	}
	return true
}

// tuneApply retunes the hat once every channel has been quiet for a moment.
func (n *Node) tuneApply() {
	n.mu.Lock()
	cfg := n.cfg.Modem
	n.mu.Unlock()
	m := n.modem.Load()
	if m == nil || !cfg.AutoTune || !n.tuneQuiet(cfg) {
		return
	}
	n.mu.Lock()
	// A search offset where nothing was heard for a while: move on.
	if t := n.tune.t; t != nil && n.tune.pending == nil {
		oldHome := t.home
		if next, changed, ok := t.searchTimeout(time.Now()); ok {
			n.tuneMovedLocked(oldHome, t.cur, next, changed)
		}
	}
	p := n.tune.pending
	n.mu.Unlock()
	if p == nil {
		return
	}
	if m.QueueLen(1) > 0 || m.QueueLen(2) > 0 {
		return
	}
	rx := uint32(int(cfg.RXFrequency) + *p)
	tx := uint32(int(cfg.TXFrequency) + cfg.TXOffset)
	err := m.Retune(rx, tx)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.tune.pending == p {
		n.tune.pending = nil
	}
	if err != nil {
		n.tune.err = "The hat refused a live retune: " + err.Error()
		n.log.Warn("auto-tune: retune failed", "err", err)
		return
	}
	if n.tune.t != nil {
		n.tune.t.cur = *p
		n.tune.t.moved = time.Now()
	}
	n.log.Info("auto-tune: retuned", "rxOffset", *p, "txOffset", cfg.TXOffset)
}

// AutoTuneStatus reports the tuner state for the web UI.
func (n *Node) AutoTuneStatus() any {
	n.mu.Lock()
	defer n.mu.Unlock()
	cfg := n.cfg.Modem
	s := TuneStatus{Enabled: cfg.AutoTune, FollowTX: cfg.AutoTuneTX, State: "off", Best: cfg.RXOffset, Offsets: []TuneOffset{}, History: []string{}}
	if live, ok := n.liveOffset(cfg); ok {
		s.Live = live
	}
	if t := n.tune.t; t != nil {
		live := s.Live
		s = t.status()
		s.Enabled, s.FollowTX, s.Live = cfg.AutoTune, cfg.AutoTuneTX, live
		if s.Offsets == nil {
			s.Offsets = []TuneOffset{}
		}
	} else if cfg.AutoTune {
		s.State = "waiting"
	}
	s.Error = n.tune.err
	s.Pending = n.tune.pending
	return s
}

// SearchAutoTune starts a wide frequency search at once: for a radio that is
// not heard at all at the current offset. The operator keys the radio every
// few seconds until a clean call is received.
func (n *Node) SearchAutoTune() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	cfg := n.cfg.Modem
	if !cfg.AutoTune {
		return errors.New("automatic tuning is off")
	}
	live, ok := n.liveOffset(cfg)
	if !ok {
		return errors.New("the modem is not connected")
	}
	if n.tune.t == nil {
		n.tune.t = newTuner(cfg.RXOffset)
	}
	t := n.tune.t
	next := t.manualSearch()
	n.log.Info("auto-tune: search started by operator", "from", t.home, "span", tuneSearchSpan)
	n.tuneMovedLocked(t.home, live, next, false)
	return nil
}

// ResetAutoTune forgets the measurements and starts again from the saved offset.
func (n *Node) ResetAutoTune() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.cfg.Modem.AutoTune {
		return errors.New("automatic tuning is off")
	}
	n.tune = autoTune{}
	return nil
}
