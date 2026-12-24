package edge

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/oled"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// hardware drives the OLED and LEDs from engine and network state.
// The display refreshes on change (checked every 250 ms) and at least once a
// second while a call is active; it dims and then blanks when idle.
func (n *Node) hardware(ctx context.Context) {
	n.mu.Lock()
	dc, lc := n.cfg.Display, n.cfg.LEDs
	n.mu.Unlock()

	var disp oled.Display
	if dc.Enabled {
		d, err := oled.Open(dc.I2CBus, dc.Address, dc.Driver == "sh1106", dc.Rotate)
		if err != nil {
			n.log.Warn("display not available", "err", err)
		} else {
			disp = d
			defer d.Close()
		}
	}
	leds := newLEDs(lc, n)
	defer leds.off()

	var fr oled.Frame
	var lastKey string
	lastChange := time.Now()
	lastDraw := time.Time{}
	asleep := false
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		st := n.snapshot()
		leds.set(st)
		if disp == nil {
			continue
		}
		now := time.Now()
		key := st.key()
		changed := key != lastKey
		if changed {
			lastKey, lastChange = key, now
		}
		// Screen saver: sleep when the status has not changed for a while.
		// A running call, a latched emergency and the setup access point
		// (whose password is shown here) keep the display on, and so does a
		// device that was not set up yet (its address and login are shown).
		if st.active || st.emergency != "" || st.wifiMode == "ap" || st.setup {
			lastChange = now
		}
		n.mu.Lock()
		sleepAfter := time.Duration(n.cfg.Display.SleepAfterSec) * time.Second
		n.mu.Unlock()
		if sleepAfter > 0 && !asleep && now.Sub(lastChange) >= sleepAfter {
			_ = disp.Power(false)
			asleep = true
			continue
		}
		if asleep {
			if now.Sub(lastChange) >= time.Second {
				continue
			}
			_ = disp.Power(true)
			asleep = false
			changed = true
		}
		// Redraw on change, every 250 ms during a call (duration), and every
		// 20 s otherwise so the clock in the footer stays current.
		if !changed && !st.active && now.Sub(lastDraw) < 20*time.Second {
			continue
		}
		lastDraw = now
		render(&fr, st)
		if err := disp.Show(&fr); err != nil {
			n.log.Warn("display write", "err", err)
		}
	}
}

type hwState struct {
	callsign  string
	setup     bool // factory login still active
	wifiMode  string
	ip        string
	ssid      string
	apPass    string
	hubOn     bool
	hubLink   bool
	modemOK   bool
	rx, tx    bool
	active    bool
	src       string
	dst       string
	alias     string
	dur       time.Duration
	emergency string
	ber       string
}

func (s hwState) key() string {
	return fmt.Sprintf("%v|%v|%s|%s|%v|%v|%v|%v|%v|%s|%s|%s|%s", s.setup, s.wifiMode, s.ip, s.ssid, s.hubOn, s.hubLink, s.modemOK,
		s.rx, s.tx, s.src, s.dst, s.alias, s.emergency)
}

func (n *Node) snapshot() hwState {
	n.mu.Lock()
	cfg := n.cfg
	n.mu.Unlock()
	st := hwState{callsign: cfg.Node.Callsign, wifiMode: n.wifi.Mode(), setup: n.eng.Store().DefaultLoginActive()}
	if st.callsign == "" {
		st.callsign = "DMR EDGE"
	}
	st.ip = primaryIP()
	if st.wifiMode == "ap" {
		st.ssid, st.apPass, st.ip = cfg.Wifi.APSSID, APPassword(cfg.Wifi), "192.168.4.1"
	}
	st.hubOn, st.hubLink = n.UplinkConnected()
	for _, c := range n.eng.Channels() {
		st.modemOK = st.modemOK || c.Online
		switch c.State {
		case "rx":
			st.rx = true
		case "tx":
			st.tx = true
		}
		if c.Call != nil && !c.Call.Restricted {
			st.active = true
			st.src = c.Call.SrcCallsign
			if st.src == "" {
				st.src = strconv.FormatUint(uint64(c.Call.Src), 10)
			}
			if c.Call.Type == "group" {
				st.dst = "TG " + strconv.FormatUint(uint64(c.Call.Dst), 10)
			} else {
				st.dst = "PRV " + strconv.FormatUint(uint64(c.Call.Dst), 10)
			}
			st.alias = c.Call.TalkerAlias
			st.dur = time.Since(c.Call.Start)
			if c.BER != nil {
				st.ber = fmt.Sprintf("%.1f%%", *c.BER)
			}
		}
	}
	if em, ok := n.eng.ActiveEmergency(); ok {
		st.emergency = em.Callsign
		if st.emergency == "" {
			st.emergency = strconv.FormatUint(uint64(em.Radio), 10)
		}
	}
	return st
}

func render(f *oled.Frame, s hwState) {
	f.Clear()
	// Status bar.
	f.Text(0, 0, trunc(s.callsign, 10), 1, false)
	flags := ""
	if s.modemOK {
		flags += "RF "
	} else {
		flags += "rf! "
	}
	if s.hubOn {
		if s.hubLink {
			flags += "HUB"
		} else {
			flags += "hub?"
		}
	}
	f.Text(oled.W-oled.TextWidth(flags, 1), 0, flags, 1, false)
	f.Rect(0, 9, oled.W, 1, true)

	switch {
	case s.emergency != "":
		f.Rect(0, 12, oled.W, 30, true)
		f.Text(4, 14, "EMERGENCY", 2, true)
		f.Text(4, 32, trunc(s.emergency, 20), 1, true)
	case s.active:
		label := "RX"
		if s.tx {
			label = "TX"
		}
		f.Text(0, 13, label, 1, false)
		f.Text(16, 12, trunc(s.src, 9), 2, false)
		f.Text(0, 30, trunc(s.dst, 21), 1, false)
		if s.alias != "" {
			f.Text(0, 39, trunc(s.alias, 21), 1, false)
		}
		f.Text(0, 48, fmt.Sprintf("%4.1fs %s", s.dur.Seconds(), s.ber), 1, false)
	case s.setup:
		for i, l := range setupLines(s) {
			f.Text(0, 12+11*i, l, 1, false)
		}
	case s.wifiMode == "ap":
		f.Text(0, 13, "SETUP WIFI:", 1, false)
		f.Text(0, 23, trunc(s.ssid, 21), 1, false)
		f.Text(0, 33, "Key "+trunc(s.apPass, 17), 1, false)
		f.Text(0, 43, "https://192.168.4.1", 1, false)
	default:
		f.Text(0, 16, "LISTENING", 2, false)
		f.Text(0, 36, trunc(s.ip, 21), 1, false)
	}
	// Footer with time.
	f.Rect(0, 55, oled.W, 1, true)
	f.Text(0, 57, time.Now().Format("15:04"), 1, false)
	if s.wifiMode != "" && s.wifiMode != "unknown" {
		m := strings.ToUpper(s.wifiMode)
		f.Text(oled.W-oled.TextWidth(m, 1), 57, m, 1, false)
	}
}

// setupLines is the screen of a device that was not set up yet: where to
// open the web UI and the factory login. At most four lines of 21 characters.
func setupLines(s hwState) []string {
	login := "Login " + store.DefaultUser + " / " + store.DefaultPassword
	switch {
	case s.wifiMode == "ap":
		return []string{"WiFi " + trunc(s.ssid, 16), "Key " + trunc(s.apPass, 17), "https://" + s.ip, login}
	case s.ip == noNetwork:
		return []string{"SETUP", "Waiting for network", "Connect LAN cable", login}
	}
	return []string{"SETUP: open browser", s.ip, login}
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

const noNetwork = "no network"

// usbPort is the USB service port (10.55.0.1), reachable only from a
// computer plugged into it and therefore never the address to show.
const usbPort = "usb0"

func primaryIP() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 || i.Name == usbPort {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
				return ipn.IP.String()
			}
		}
	}
	return noNetwork
}

// ---- LEDs via pinctrl (Raspberry Pi OS), states mirror hardware truth ----

type ledDriver struct {
	cfg   LEDCfg
	state map[int]bool
	ok    bool
	blink bool
}

func newLEDs(c LEDCfg, n *Node) *ledDriver {
	d := &ledDriver{cfg: c, state: map[int]bool{}}
	if !c.Enabled {
		return d
	}
	if _, err := exec.LookPath("pinctrl"); err != nil {
		n.log.Warn("pinctrl not found, LEDs disabled")
		return d
	}
	d.ok = true
	for _, p := range []int{c.Hub, c.RX, c.TX, c.Alarm} {
		if p > 0 {
			_ = exec.Command("pinctrl", "set", strconv.Itoa(p), "op", "dl").Run()
			d.state[p] = false
		}
	}
	return d
}

func (d *ledDriver) pin(p int, on bool) {
	if !d.ok || p <= 0 || d.state[p] == on {
		return
	}
	v := "dl"
	if on {
		v = "dh"
	}
	if exec.Command("pinctrl", "set", strconv.Itoa(p), "op", v).Run() == nil {
		d.state[p] = on
	}
}

func (d *ledDriver) set(s hwState) {
	if !d.ok {
		return
	}
	d.blink = !d.blink
	d.pin(d.cfg.Hub, s.hubLink || (!s.hubOn && s.modemOK))
	d.pin(d.cfg.RX, s.rx)
	d.pin(d.cfg.TX, s.tx)
	d.pin(d.cfg.Alarm, s.emergency != "" && d.blink || !s.modemOK)
}

func (d *ledDriver) off() {
	for p := range d.state {
		d.pin(p, false)
	}
}
