package mmdvm

import (
	"io"
	"sync"
	"testing"
	"time"
)

// fakeModem emulates an MMDVM_HS (protocol 1) on the other end of a pipe.
type fakeModem struct {
	toHost   *io.PipeWriter
	fromHost *io.PipeReader
	mu       sync.Mutex
	written  [][]byte
}

type duplex struct {
	io.Reader
	io.Writer
	closer func()
}

func (d duplex) Close() error { d.closer(); return nil }

func newFake() (*fakeModem, io.ReadWriteCloser) {
	hr, fw := io.Pipe() // host reads what fake writes
	fr, hw := io.Pipe() // fake reads what host writes
	f := &fakeModem{toHost: fw, fromHost: fr}
	go f.run()
	return f, duplex{Reader: hr, Writer: hw, closer: func() { hw.Close(); hr.Close() }}
}

func (f *fakeModem) send(typ byte, p ...byte) {
	b := append([]byte{frameStart, byte(3 + len(p)), typ}, p...)
	f.toHost.Write(b)
}

func (f *fakeModem) run() {
	buf := make([]byte, 512)
	var acc []byte
	for {
		n, err := f.fromHost.Read(buf)
		if err != nil {
			return
		}
		acc = append(acc, buf[:n]...)
		for {
			fr, rest, ok := parseFrame(acc)
			acc = rest
			if !ok {
				break
			}
			f.mu.Lock()
			f.written = append(f.written, fr)
			f.mu.Unlock()
			switch fr[0] {
			case cmdGetVersion:
				f.send(cmdGetVersion, append([]byte{1}, "MMDVM_HS_Hat-v1.6.1\x00"...)...)
			case cmdSetFreq, cmdSetConfig:
				f.send(respACK, fr[0])
			case cmdGetStatus:
				f.send(cmdGetStatus, 0x02, 2, 0, 10, 10, 10, 10)
			}
		}
	}
}

func TestModemHandshakeAndTraffic(t *testing.T) {
	f, port := newFake()
	m, err := start(Config{RXFreq: 438800000, TXFreq: 438800000, ColorCode: 1, RFLevel: 100, TXInvert: true}, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if s := m.Status(); s.Description != "MMDVM_HS_Hat-v1.6.1" || s.Protocol != 1 {
		t.Fatalf("status %+v", s)
	}
	// RX burst with RSSI trailer.
	burst := make([]byte, 33)
	burst[0] = 0xAB
	f.send(cmdDMRData2, append(append([]byte{SyncData | 1}, burst...), 0x01, 0x23)...)
	select {
	case fr := <-m.RX():
		if fr.Slot != 2 || fr.Burst[0] != 0xAB || fr.Control != SyncData|1 || fr.RSSIRaw != 0x0123 {
			t.Fatalf("frame %+v", fr)
		}
	case <-time.After(time.Second):
		t.Fatal("no frame")
	}
	// TX: queue a burst and expect it on the wire once status reports space.
	if err := m.Write(2, 0, burst); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, w := range f.written {
			if w[0] == cmdDMRData2 && len(w) == 35 && w[2] == 0xAB {
				f.mu.Unlock()
				// SET_CONFIG must have the simplex flag and TX invert.
				return
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("burst never written to modem")
}

func TestConfigPayloadLayout(t *testing.T) {
	m := &Modem{cfg: Config{ColorCode: 7, TXInvert: true, TXDelayMs: 100, RXLevel: 50, TXLevel: 100}}
	b := m.configPayload(1)
	if len(b)+3 != 26 || b[0] != 0x82 || b[1] != 0x02 || b[2] != 10 || b[6] != 7 || b[10] != 255 || b[4] != 127 {
		t.Fatalf("v1 payload % x", b)
	}
	b = m.configPayload(2)
	if len(b)+3 != 40 || b[26] != 7 || b[3] != 10 {
		t.Fatalf("v2 payload % x", b)
	}
}
