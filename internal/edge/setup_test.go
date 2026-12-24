package edge

import (
	"strings"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/oled"
)

func TestParseLink(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		want link
	}{
		"lan": {"eth0:ethernet:connected:Wired connection 1\nwlan0:wifi:disconnected:\nlo:loopback:connected (externally):lo",
			link{lan: true}},
		"lan waiting for dhcp": {"eth0:ethernet:connecting (getting IP configuration):Wired connection 1\nwlan0:wifi:disconnected:",
			link{lanWait: true}},
		"no cable": {"eth0:ethernet:unavailable:\nwlan0:wifi:connected:dmr-ap", link{wifi: true, con: "dmr-ap"}},
		"usb service port is not a lan": {"usb0:ethernet:connected:dmr-usb\nwlan0:wifi:connected:dmr-wifi-0",
			link{wifi: true, con: "dmr-wifi-0"}},
	} {
		if got := parseLink(c.out, "wlan0"); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestAPWait(t *testing.T) {
	nets := []WifiNet{{SSID: "x"}}
	for _, c := range []struct {
		cfg  WifiCfg
		want time.Duration
	}{{WifiCfg{}, apGrace}, {WifiCfg{Networks: nets}, 30 * time.Second},
		{WifiCfg{Networks: nets, FallbackSec: 5}, apGrace}, {WifiCfg{Networks: nets, FallbackSec: 60}, time.Minute}} {
		if got := apWait(c.cfg); got != c.want {
			t.Errorf("%+v: %v, want %v", c.cfg, got, c.want)
		}
	}
}

func TestSetupScreen(t *testing.T) {
	for name, c := range map[string]struct {
		s    hwState
		want string
	}{
		"dhcp":       {hwState{ip: "192.168.100.100", wifiMode: "lan"}, "192.168.100.100"},
		"ap":         {hwState{ip: "192.168.4.1", wifiMode: "ap", ssid: "DMR-Setup", apPass: "dmr-1a2b3c4d"}, "dmr-1a2b3c4d"},
		"no network": {hwState{ip: noNetwork}, "Connect LAN cable"},
	} {
		lines := setupLines(c.s)
		all := strings.Join(lines, "\n")
		if !strings.Contains(all, c.want) || !strings.Contains(all, "admin / admin") {
			t.Errorf("%s: %q", name, lines)
		}
		for _, l := range lines {
			if oled.TextWidth(l, 1) > oled.W {
				t.Errorf("%s: line too wide: %q", name, l)
			}
		}
		if len(lines) > 4 {
			t.Errorf("%s: %d lines overlap the footer", name, len(lines))
		}
		// Render as text for -v.
		var f oled.Frame
		c.s.setup, c.s.callsign, c.s.modemOK = true, "DMR EDGE", true
		render(&f, c.s)
		var b strings.Builder
		for y := 0; y < oled.H; y += 2 {
			for x := 0; x < oled.W; x++ {
				up, lo := f[y/8*oled.W+x]>>(y%8)&1, f[(y+1)/8*oled.W+x]>>((y+1)%8)&1
				b.WriteString([]string{" ", "▀", "▄", "█"}[up+2*lo])
			}
			b.WriteByte('\n')
		}
		t.Logf("%s\n%s", name, b.String())
	}
	a, b := hwState{ip: "10.0.0.2"}, hwState{ip: "10.0.0.2", setup: true}
	if a.key() == b.key() {
		t.Error("finishing the setup must redraw the display")
	}
}
