package homebrew

import (
	"context"
	"testing"
	"time"
)

func TestDMRDRoundTrip(t *testing.T) {
	p := Packet{Seq: 7, Src: 2620001, Dst: 262, PeerID: 2620001101, Slot: 2, Private: true,
		FrameType: FrameDataSync, DTypeVSeq: 6, StreamID: 0xdeadbeef, BER: 3, RSSI: 70}
	for i := range p.Burst {
		p.Burst[i] = byte(i)
	}
	q, err := Unmarshal(p.Marshal())
	if err != nil || q != p {
		t.Fatalf("round trip mismatch: %+v vs %+v (%v)", p, q, err)
	}
}

func TestRPTCRoundTrip(t *testing.T) {
	c := PeerConfig{Callsign: "DL1ABC", RXFreq: 438800000, TXFreq: 438800000, Power: 1, ColorCode: 1,
		Latitude: 50.1109, Longitude: 8.6821, Height: 10, Location: "Frankfurt", Description: "edge", Slots: '4',
		SoftwareID: "dmr-edge", PackageID: "0.1.0"}
	b := c.MarshalRPTC(1234)
	if len(b) != 302 {
		t.Fatalf("len %d", len(b))
	}
	id, d, err := ParseRPTC(b)
	if err != nil || id != 1234 || d.Callsign != "DL1ABC" || d.RXFreq != c.RXFreq || d.ColorCode != 1 ||
		d.Location != "Frankfurt" || d.Slots != '4' || d.SoftwareID != "dmr-edge" || d.Latitude < 50.1 {
		t.Fatalf("parse: %+v %v", d, err)
	}
}

func TestLoginAndTraffic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, err := Listen("127.0.0.1:0", func(id uint32) (string, bool) { return "secret", id == 1001 }, nil)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Run(ctx)
	addr := srv.conn.LocalAddr().String()

	bad := NewClient(ClientConfig{Address: addr, ID: 1001, Password: "wrong", Peer: PeerConfig{Callsign: "X"}}, nil)
	bctx, bcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	go bad.Run(bctx)
	time.Sleep(1200 * time.Millisecond)
	if st, _, _ := bad.State(); st == StateConnected {
		t.Fatal("wrong password must not connect")
	}
	bcancel()

	cl := NewClient(ClientConfig{Address: addr, ID: 1001, Password: "secret", Peer: PeerConfig{Callsign: "DL1ABC"}}, nil)
	go cl.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, _, _ := cl.State(); st == StateConnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("client did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}
	ev := <-srv.Events()
	for !ev.Online {
		ev = <-srv.Events()
	}
	if ev.Peer.Config.Callsign != "DL1ABC" {
		t.Fatalf("event %+v", ev)
	}
	if err := cl.Send(Packet{Src: 1, Dst: 9, Slot: 2, StreamID: 5}); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-srv.RX():
		if p.PeerID != 1001 || p.Dst != 9 {
			t.Fatalf("got %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server got nothing")
	}
	if err := srv.Send(1001, Packet{Src: 2, Dst: 3, Slot: 2}); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-cl.RX():
		if p.Src != 2 {
			t.Fatalf("got %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client got nothing")
	}
}
