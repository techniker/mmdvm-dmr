package web

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	loginTries  = 10               // failed logins per client …
	loginWindow = 10 * time.Minute // … within this time
)

// loginLimit slows down password guessing.
type loginLimit struct {
	mu    sync.Mutex
	tries map[string][]time.Time
}

// take counts an attempt of a client; false when it has used up its tries.
// giveBack removes the attempt again.
func (l *loginLimit) take(client string) (giveBack func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.tries == nil {
		l.tries = map[string][]time.Time{}
	}
	if len(l.tries) >= 1000 { // forget clients that stopped trying
		for c, t := range l.tries {
			if now.Sub(t[len(t)-1]) >= loginWindow {
				delete(l.tries, c)
			}
		}
	}
	var recent []time.Time
	for _, t := range l.tries[client] {
		if now.Sub(t) < loginWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= loginTries {
		l.tries[client] = recent
		return nil, false
	}
	l.tries[client] = append(recent, now)
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		t := l.tries[client]
		for i := range t {
			if t[i].Equal(now) {
				t = append(t[:i:i], t[i+1:]...)
				break
			}
		}
		if len(t) == 0 {
			delete(l.tries, client)
			return
		}
		l.tries[client] = t
	}, true
}

// trustedProxies are the reverse proxies whose X-Real-IP header is believed.
var trustedProxies []netip.Prefix

// SetTrustedProxies takes a comma-separated list of addresses and networks.
// It is called by main before the server starts.
func SetTrustedProxies(list string) error {
	var out []netip.Prefix
	for _, f := range strings.Split(list, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return fmt.Errorf("trusted proxy %q is not an address or network", f)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p)
	}
	trustedProxies = out
	return nil
}

// clientKey identifies the client for the login limit: its address, or its
// /64 network with IPv6, where one client has many addresses.
func clientKey(r *http.Request) string {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	a := ap.Addr().Unmap()
	for _, p := range trustedProxies {
		if p.Contains(a) {
			if real, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
				a = real.Unmap()
			}
			break
		}
	}
	if a.Is6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}
