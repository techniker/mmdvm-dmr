package homebrew

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"
)

// Strangers can neither disconnect a hotspot nor fill the peer list.
func TestLoginRequestChangesNothing(t *testing.T) {
	srv, err := Listen("127.0.0.1:0", func(uint32) (string, bool) { return "secret", true }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Run(ctx)
	addr := srv.conn.LocalAddr().String()
	cl := NewClient(ClientConfig{Address: addr, ID: 1001, Password: "secret", Peer: PeerConfig{Callsign: "DL1ABC"}}, slog.New(slog.DiscardHandler))
	go cl.Run(ctx)
	online := func() bool { p := srv.Peers(); return len(p) == 1 && p[0].Online }
	for i := 0; i < 100 && !online(); i++ {
		time.Sleep(30 * time.Millisecond)
	}
	if !online() {
		t.Fatal("hotspot did not connect")
	}
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	reply := make([]byte, 100)
	for _, id := range []byte{0xE9, 1, 2, 3} { // 0x3E9 = 1001
		login := []byte{'R', 'P', 'T', 'L', 0, 0, 3, id}
		_, _ = c.Write(login)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if n, err := c.Read(reply); err != nil || n != 10 || string(reply[:6]) != "RPTACK" {
			t.Fatalf("no challenge: %q %v", reply[:n], err)
		}
		_, _ = c.Write(append([]byte{'R', 'P', 'T', 'K', 0, 0, 3, id}, make([]byte, 32)...))
		if n, err := c.Read(reply); err != nil || string(reply[:6]) != "MSTNAK" {
			t.Fatalf("wrong password not refused: %q %v", reply[:n], err)
		}
	}
	if !online() {
		t.Fatalf("peers after failed logins: %+v", srv.Peers())
	}
}

func TestRPTCRejectsNaN(t *testing.T) {
	b := PeerConfig{Callsign: "DL1ABC", Latitude: 50, Longitude: 8}.MarshalRPTC(1001)
	copy(b[8+30:], "NaN     ")
	if _, c, err := ParseRPTC(b); err != nil || c.Latitude != 0 {
		t.Fatalf("%v %v", c.Latitude, err)
	}
}
