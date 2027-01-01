package edge

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/sysutil"
)

// wifiManager keeps the Pi on a known network and falls back to an access
// point (192.168.4.1) when none is reachable and no LAN cable is connected.
// It drives NetworkManager via nmcli.
type wifiManager struct {
	log       *slog.Logger
	mu        sync.Mutex
	mode      string // client | ap | lan | unknown
	lostSince time.Time
	apSince   time.Time
	iface     string
	scanCache []map[string]any // last scan before the AP came up
}

const (
	apCon      = "dmr-ap"
	clientPref = "dmr-wifi-"

	// apGrace is the minimum wait before the access point opens, so that a
	// LAN port gets its link and DHCP address first after a boot.
	apGrace = 15 * time.Second
)

func newWifiManager(log *slog.Logger) *wifiManager {
	return &wifiManager{log: log, mode: "unknown", iface: "wlan0"}
}

func nmcli(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nmcli", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func available() bool {
	_, err := exec.LookPath("nmcli")
	return err == nil
}

// apply writes the client and AP connection profiles.
func (w *wifiManager) apply(c WifiCfg) {
	if !available() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if out, err := nmcli("-t", "-f", "NAME", "con", "show"); err == nil {
		for _, name := range strings.Split(out, "\n") {
			if strings.HasPrefix(name, clientPref) {
				_, _ = nmcli("con", "delete", name)
			}
		}
	}
	for i, n := range c.Networks {
		if n.SSID == "" {
			continue
		}
		name := fmt.Sprintf("%s%d", clientPref, i)
		args := []string{"con", "add", "type", "wifi", "ifname", w.iface, "con-name", name, "ssid", n.SSID,
			"connection.autoconnect", "yes", "connection.autoconnect-priority", strconv.Itoa(n.Priority)}
		if n.PSK != "" {
			args = append(args, "wifi-sec.key-mgmt", "wpa-psk", "wifi-sec.psk", n.PSK)
		}
		if out, err := nmcli(args...); err != nil {
			w.log.Error("wifi profile", "ssid", n.SSID, "err", err, "out", out)
		}
	}
	_, _ = nmcli("con", "delete", apCon)
	ssid := c.APSSID
	if ssid == "" {
		ssid = "DMR-Setup"
	}
	args := []string{"con", "add", "type", "wifi", "ifname", w.iface, "con-name", apCon, "ssid", ssid,
		"connection.autoconnect", "no", "802-11-wireless.mode", "ap", "802-11-wireless.band", "bg",
		"802-11-wireless.channel", "6",
		// WPA2-only CCMP like "nmcli dev wifi hotspot"; brcmfmac AP mode does not
		// cope with mixed TKIP, and PMF keeps some phones from joining.
		"wifi-sec.proto", "rsn", "wifi-sec.pairwise", "ccmp", "wifi-sec.group", "ccmp", "wifi-sec.pmf", "disable",
		"ipv4.method", "shared", "ipv4.addresses", "192.168.4.1/24", "ipv6.method", "disabled"}
	args = append(args, "wifi-sec.key-mgmt", "wpa-psk", "wifi-sec.psk", APPassword(c))
	if out, err := nmcli(args...); err != nil {
		w.log.Error("wifi ap profile", "err", err, "out", out)
	}
	if c.Country != "" {
		_ = exec.Command("iw", "reg", "set", c.Country).Run()
	}
	w.lostSince = time.Time{}
}

// link is the state of the network devices as NetworkManager sees them.
type link struct {
	wifi    bool   // Wi-Fi connected (client or own access point)
	con     string // its connection profile
	lan     bool   // Ethernet connected
	lanWait bool   // Ethernet has a link and is waiting for an address
}

func (w *wifiManager) state() link {
	out, err := nmcli("-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "dev")
	if err != nil {
		return link{}
	}
	return parseLink(out, w.iface)
}

func parseLink(out, iface string) link {
	var l link
	for _, line := range strings.Split(out, "\n") {
		f := splitEscaped(line)
		if len(f) < 4 {
			continue
		}
		switch {
		case f[0] == iface:
			l.wifi, l.con = f[2] == "connected", f[3]
		case f[1] == "ethernet" && f[0] != usbPort:
			l.lan = l.lan || f[2] == "connected"
			l.lanWait = l.lanWait || strings.HasPrefix(f[2], "connecting")
		}
	}
	return l
}

// apWait is how long the network must be gone before the access point opens.
func apWait(c WifiCfg) time.Duration {
	if len(c.Networks) == 0 {
		return apGrace
	}
	if c.FallbackSec <= 0 {
		return 30 * time.Second
	}
	return max(apGrace, time.Duration(c.FallbackSec)*time.Second)
}

func (w *wifiManager) apClients() int {
	out, err := exec.Command("iw", "dev", w.iface, "station", "dump").Output()
	if err != nil {
		return 0
	}
	return strings.Count(string(out), "Station ")
}

// run supervises the link: client first, AP fallback, periodic retry of client mode.
func (w *wifiManager) run(ctx context.Context, cfg func() WifiCfg) {
	if !available() {
		w.log.Warn("nmcli not found, wifi management disabled")
		return
	}
	// NetworkManager may have the radio switched off in its saved state.
	if out, err := nmcli("radio", "wifi", "on"); err != nil {
		w.log.Warn("wifi: enabling radio failed", "err", err, "out", out)
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c := cfg()
		l := w.state()
		w.mu.Lock()
		switch {
		case l.wifi && l.con == apCon:
			w.mode = "ap"
			if l.lan && w.apClients() == 0 {
				w.log.Info("wifi: LAN connected, closing the access point")
				_, _ = nmcli("con", "down", apCon)
				w.mode, w.lostSince = "lan", time.Time{}
				break
			}
			// Retry client mode every 3 minutes while nobody uses the AP.
			if len(c.Networks) > 0 && time.Since(w.apSince) > 3*time.Minute && w.apClients() == 0 {
				w.log.Info("wifi: leaving AP to retry known networks")
				_, _ = nmcli("con", "down", apCon)
				w.mode, w.lostSince = "unknown", time.Now()
			}
		case l.wifi:
			w.mode, w.lostSince = "client", time.Time{}
		case l.lan:
			w.mode, w.lostSince = "lan", time.Time{}
		case l.lanWait:
			w.mode = "unknown"
		default:
			w.mode = "unknown"
			if w.lostSince.IsZero() {
				w.lostSince = time.Now()
			}
			if time.Since(w.lostSince) > apWait(c) {
				w.log.Warn("wifi: no network, starting access point", "ssid", c.APSSID)
				w.mu.Unlock()
				if res, err := w.scan(); err == nil && len(res) > 0 {
					w.mu.Lock()
					w.scanCache = res
					w.mu.Unlock()
				}
				w.mu.Lock()
				if out, err := nmcli("con", "up", apCon); err != nil {
					w.log.Error("wifi: AP start failed", "err", err, "out", out)
				} else {
					w.mode, w.apSince = "ap", time.Now()
				}
				w.lostSince = time.Time{}
			}
		}
		w.mu.Unlock()
	}
}

func (w *wifiManager) scan() ([]map[string]any, error) {
	if !available() {
		return []map[string]any{}, nil
	}
	// A rescan in AP mode disconnects the clients of the setup network.
	rescan := "yes"
	if w.Mode() == "ap" {
		rescan = "no"
	}
	out, err := nmcli("-t", "-f", "SSID,SIGNAL,SECURITY", "dev", "wifi", "list", "--rescan", rescan)
	if err != nil {
		return nil, fmt.Errorf("scan failed: %s", out)
	}
	seen := map[string]bool{}
	res := []map[string]any{}
	for _, l := range strings.Split(out, "\n") {
		f := splitEscaped(l)
		if len(f) < 3 || f[0] == "" || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		sig, _ := strconv.Atoi(f[1])
		res = append(res, map[string]any{"ssid": f[0], "signal": sig, "security": f[2]})
	}
	if rescan == "no" && len(res) == 0 {
		w.mu.Lock()
		res = append(res, w.scanCache...)
		w.mu.Unlock()
	}
	return res, nil
}

// splitEscaped splits nmcli terse output, honouring "\:" escapes.
func splitEscaped(l string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l):
			i++
			cur.WriteByte(l[i])
		case l[i] == ':':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(l[i])
		}
	}
	return append(out, cur.String())
}

func (w *wifiManager) status() map[string]any {
	w.mu.Lock()
	mode := w.mode
	w.mu.Unlock()
	st := map[string]any{"mode": mode, "ssid": "", "ip": "", "signal": 0}
	if !available() {
		return st
	}
	if mode == "lan" {
		st["ip"] = primaryIP()
		return st
	}
	if out, err := nmcli("-t", "-f", "ACTIVE,SSID,SIGNAL", "dev", "wifi"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			f := splitEscaped(l)
			if len(f) >= 3 && f[0] == "yes" {
				st["ssid"] = f[1]
				st["signal"], _ = strconv.Atoi(f[2])
			}
		}
	}
	if out, err := nmcli("-g", "IP4.ADDRESS", "dev", "show", w.iface); err == nil {
		st["ip"] = strings.SplitN(strings.Split(out, "|")[0], "/", 2)[0]
	}
	if mode == "ap" {
		st["clients"] = w.apClients()
	}
	return st
}

// Mode returns client, ap, lan or unknown.
func (w *wifiManager) Mode() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mode
}

// apKey is the access point key of this device, see loadAPKey.
var apKey string

// APPassword is the configured key of the access point or, if none is set, the
// random one of this device (shown on the OLED in AP mode).
func APPassword(c WifiCfg) string {
	if c.APPSK != "" {
		return c.APPSK
	}
	return apKey
}

// loadAPKey reads the random access point key and creates it on first use.
// Letters and digits that look alike on the display are left out.
func loadAPKey(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "ap-key")
	if b, err := os.ReadFile(path); err == nil {
		if k := strings.TrimSpace(string(b)); len(k) >= 8 {
			return k, nil
		}
	}
	const chars = "abcdefghjkmnpqrstuvwxyz23456789"
	k := make([]byte, 12)
	for i := range k {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			return "", err
		}
		k[i] = chars[n.Int64()]
	}
	return string(k), sysutil.WriteFileAtomic(path, append(k, '\n'), 0o600)
}
