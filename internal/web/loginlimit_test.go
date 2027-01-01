package web

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"sixtopia.net/mmdvm-dmr/internal/model"
)

func TestLoginLimit(t *testing.T) {
	var l loginLimit
	var passed atomic.Int32
	var wg sync.WaitGroup
	for range 200 { // guesses in parallel count as well
		wg.Go(func() {
			if _, ok := l.take("a"); ok {
				passed.Add(1)
			}
		})
	}
	wg.Wait()
	if passed.Load() != loginTries {
		t.Fatalf("%d attempts passed", passed.Load())
	}
	for range 3 * loginTries { // successful logins do not count
		back, ok := l.take("b")
		if !ok {
			t.Fatal("other client blocked")
		}
		back()
	}
	if len(l.tries) != 1 {
		t.Fatalf("%d clients remembered", len(l.tries))
	}
}

func TestClientKey(t *testing.T) {
	defer SetTrustedProxies("")
	for _, c := range []struct{ proxies, remote, header, want string }{
		{"", "10.0.0.2:5", "1.2.3.4", "10.0.0.2"}, // nobody is trusted by default
		{"10.0.0.2", "10.0.0.2:5", "1.2.3.4", "1.2.3.4"},
		{"10.0.0.2", "10.0.0.3:5", "1.2.3.4", "10.0.0.3"},
		{"10.0.0.0/8, 192.168.1.1", "10.9.9.9:5", "", "10.9.9.9"},
		{"", "[2001:db8::1]:5", "", "2001:db8::/64"},
		{"", "[fe80::1%eth0]:5", "", "fe80::/64"},
	} {
		if err := SetTrustedProxies(c.proxies); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Real-IP", c.header)
		if got := clientKey(r); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	if SetTrustedProxies("proxy.local") == nil {
		t.Error("host name accepted")
	}
}

// Anonymous visitors get no user names, announcement texts or real names.
func TestPublicViewHidesNames(t *testing.T) {
	ch := model.Channel{ID: "edge:2", Owner: "anna: TTS some text", Call: &model.CallInfo{Src: 1, TalkerAlias: "Anna"}}
	if c := visibleChannels([]model.Channel{ch}, nil)[0]; c.Owner != "" || c.Call.TalkerAlias != "" {
		t.Error("name in the channel list")
	}
	if c := visibleChannels([]model.Channel{ch}, &model.User{Role: "viewer"})[0]; c.Owner == "" {
		t.Error("owner hidden from signed-in users")
	}
	if c := redact(model.Event{Type: "channel", Data: ch}).Data.(model.Channel); c.Owner != "" || c.Call.TalkerAlias != "" || c.Call.Src != 1 {
		t.Error("name in the channel event, or call lost")
	}
	if ch.Call.TalkerAlias == "" {
		t.Error("shared call changed")
	}
	if c := redact(model.Event{Type: "call_start", Data: model.Call{SrcName: "Anna", TalkerAlias: "Anna"}}).Data.(model.Call); c.SrcName != "" || c.TalkerAlias != "" {
		t.Error("name in the call event")
	}
}
