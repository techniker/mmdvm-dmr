package edge

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/hub"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
	"sixtopia.net/mmdvm-dmr/internal/web"
)

// A real hotspot pairs with a real hub, connects, and is disconnected when
// the hub removes it from the list.
func TestPairWithHub(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := c.LocalAddr().String()
	c.Close()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), log)
	defer func() { e.Close(); st.Close() }()
	cfg := hub.Defaults()
	cfg.Homebrew.Listen = listen
	h := hub.New(filepath.Join(dir, "config.json"), dir, "test", e, cfg, log, nil, func() {})
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ws := web.New(e, h, fstest.MapFS{"index.html": {Data: []byte("x")}}, log)
	srv := httptest.NewTLSServer(ws)
	defer srv.Close()
	admin := srv.Client()
	post := func(path, body, cookie string) (int, string, string) {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		ws.ServeHTTP(w, r)
		return w.Code, w.Body.String(), strings.Split(w.Header().Get("Set-Cookie"), ";")[0]
	}
	code, body, cookie := post("/api/setup", `{"username":"admin","password":"long enough","code":"`+ws.SetupCode()+`"}`, "")
	if code != 200 {
		t.Fatal(body)
	}
	_, body, _ = post("/api/pairing", "", cookie)
	pairing := strings.Split(strings.SplitAfter(body, `"code":"`)[1], `"`)[0]

	n := configNode(t)
	n.cfg.Modem.Port = filepath.Join(dir, "no-modem")
	n.pairClient = admin
	n.root = ctx
	if _, _, err := n.PairWithHub(ctx, srv.URL, pairing); err == nil {
		t.Fatal("paired without a DMR ID")
	}
	n.cfg.Node.DMRID, n.cfg.Node.Callsign = 2620001, "DL1ABC"
	n.cfg.Uplink.Options = "kept"
	if _, _, err := n.PairWithHub(ctx, srv.URL, "AAAA-AAAA"); err == nil {
		t.Fatal("wrong code accepted")
	}
	if n.cfg.Uplink.Enabled {
		t.Fatal("settings changed by a failed pairing")
	}
	if name, _, err := n.PairWithHub(ctx, srv.URL, pairing); err != nil || name != "DMR Hub" {
		t.Fatal(name, err)
	}
	if u := n.cfg.Uplink; u.Options != "kept" || !u.Enabled || u.Address != "127.0.0.1" {
		t.Errorf("uplink %+v", u)
	}
	wait := func(want bool, limit time.Duration) bool {
		for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if _, up := n.UplinkConnected(); up == want {
				return true
			}
		}
		return false
	}
	if !wait(true, 10*time.Second) {
		t.Fatal("hotspot did not connect after pairing")
	}
	if _, _, err := n.PairWithHub(ctx, srv.URL, pairing); err == nil {
		t.Error("code used twice")
	}
	if _, _, err := h.AddHotspot(2620001, "OTHER"); err == nil {
		t.Error("the ID of a paired hotspot was taken over")
	}
	if _, _, err := h.PutConfig([]byte(`{"homebrew":{"peers":[]}}`)); err != nil {
		t.Fatal(err)
	}
	if !wait(false, 20*time.Second) {
		t.Error("a removed hotspot stays connected")
	}
}
