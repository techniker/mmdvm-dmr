package engine

import (
	"bytes"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

const (
	ctlDispatcher = 0x314892
	ctlRadio      = 0x31465F
)

func ctlRig(t *testing.T, frame string) *rig {
	t.Helper()
	r := newRig(t, ctlDispatcher)
	r.e.SetConfig(Config{DispatcherID: ctlDispatcher, HangTime: 200 * time.Millisecond, DataPreambles: 1, RemoteMonitorFrame: frame})
	return r
}

func (r *rig) hear(t *testing.T, frame string) {
	t.Helper()
	r.hearFrom(t, "rf", frame)
}

func (r *rig) hearFrom(t *testing.T, origin, frame string) {
	t.Helper()
	raw, err := hex.DecodeString(frame)
	if err != nil || len(raw) != 10 {
		t.Fatalf("bad frame %q", frame)
	}
	b := Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: origin, At: time.Now()}
	dmr.EncodeCSBK(dmr.ParseCSBK([10]byte(raw)), b.Data[:])
	r.e.Observe(b)
}

// lastFrame is the last CSBK sent, in hex; preambles must come before it.
func (r *rig) lastFrame(t *testing.T) string {
	t.Helper()
	var out []Burst
	waitFor(t, "preamble and command", func() bool { // held back while the channel is busy
		out = append(out, r.take()...)
		return len(out) >= 2
	})
	cs, ok := dmr.DecodeCSBK(out[len(out)-1].Data[:])
	if !ok {
		t.Fatal("no CSBK")
	}
	b := cs.Bytes()
	return hex.EncodeToString(b[:])
}

func (r *rig) state(t *testing.T, id string) string {
	t.Helper()
	l, err := r.st.Commands(20)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range l {
		if c.ID == id {
			return c.State
		}
	}
	t.Fatalf("command %s not stored", id)
	return ""
}

func (r *rig) inhibited(id uint32) bool {
	s, _ := r.st.Subscriber(id)
	return s.Inhibited
}

func TestInhibitAndUninhibit(t *testing.T) {
	r := ctlRig(t, "")
	check, err := r.e.SendCommand("radio_check", ctlRadio, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	r.take()
	off, err := r.e.SendCommand("inhibit", ctlRadio, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	if f := r.lastFrame(t); f != "a410007f31489231465f" {
		t.Fatalf("inhibit frame %s", f)
	}
	if r.inhibited(ctlRadio) {
		t.Fatal("disabled before the radio confirmed")
	}
	r.hear(t, "a41000fe31489231465f") // the other answer does not count
	if s := r.state(t, off.ID); s != "sent" {
		t.Fatalf("inhibit %s after an uninhibit answer", s)
	}
	r.hear(t, "a41000ff31489231465f")
	if s := r.state(t, off.ID); s != "acked" || !r.inhibited(ctlRadio) {
		t.Fatalf("inhibit %s, inhibited %v", s, r.inhibited(ctlRadio))
	}
	if s := r.state(t, check.ID); s != "sent" {
		t.Fatalf("radio check %s after an inhibit answer", s)
	}
	on, err := r.e.SendCommand("uninhibit", ctlRadio, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	if f := r.lastFrame(t); f != "a410007e31489231465f" {
		t.Fatalf("uninhibit frame %s", f)
	}
	r.hear(t, "a41000fe31489231465f")
	if s := r.state(t, on.ID); s != "acked" || r.inhibited(ctlRadio) {
		t.Fatalf("uninhibit %s, inhibited %v", s, r.inhibited(ctlRadio))
	}
}

// A command held back by a busy channel must not be reported as unanswered
// and then take effect.
func TestCommandTimeoutStartsWhenSent(t *testing.T) {
	r := ctlRig(t, "")
	cmd, err := r.e.SendCommand("inhibit", ctlRadio, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	r.e.mu.Lock()
	c := r.e.chans["rf:2"]
	c.pending = []Burst{{}}
	r.e.tickCommandsLocked(time.Now().Add(time.Minute))
	_, waiting := r.e.cmds[cmd.ID]
	c.pending = nil
	r.e.tickCommandsLocked(time.Now().Add(2 * time.Minute))
	_, after := r.e.cmds[cmd.ID]
	r.e.mu.Unlock()
	if !waiting || after || r.state(t, cmd.ID) != "timeout" {
		t.Fatalf("waiting %v, after %v, state %s", waiting, after, r.state(t, cmd.ID))
	}
}

// Commands of other radios, also those aimed at us, are neither answered nor
// taken for a confirmation.
func TestForeignInhibitRequestIsIgnored(t *testing.T) {
	r := ctlRig(t, "")
	r.hear(t, "a410007f31465f314892")
	r.hear(t, "a410007f31489231465f")
	if n := len(r.take()); n != 0 {
		t.Fatalf("%d bursts sent", n)
	}
	if r.inhibited(ctlRadio) || r.inhibited(ctlDispatcher) {
		t.Fatal("request taken for a confirmation")
	}
}

func TestControlTargets(t *testing.T) {
	r := ctlRig(t, "9D100000TTTTTTSSSSSS")
	for _, typ := range []string{"inhibit", "uninhibit", "remote_monitor"} {
		// None, us, gateway, all-call, and an ID that 24 bits would cut to radio 1.
		for _, id := range []uint32{0, ctlDispatcher, 0xFFFCE0, 0xFFFFFF, 0x1000001} {
			if _, err := r.e.SendCommand(typ, id, nil, "op"); err == nil {
				t.Errorf("%s accepted target %d", typ, id)
			}
		}
	}
	if n := len(r.take()); n != 0 {
		t.Fatalf("%d bursts sent", n)
	}
}

func TestRemoteMonitor(t *testing.T) {
	r := ctlRig(t, "")
	if _, err := r.e.SendCommand("remote_monitor", ctlRadio, nil, "op"); err == nil {
		t.Fatal("sent without a configured frame")
	}
	if n := len(r.take()); n != 0 {
		t.Fatalf("%d bursts sent", n)
	}
	for frame, want := range map[string]string{
		"9D 10 00 12 TTTTTT SSSSSS": "9d10001231465f314892",
		"9d100012SSSSSSTTTTTT":      "9d10001231489231465f",
	} {
		r := ctlRig(t, frame)
		cmd, err := r.e.SendCommand("remote_monitor", ctlRadio, nil, "op")
		if err != nil {
			t.Fatal(err)
		}
		if f := r.lastFrame(t); f != want {
			t.Fatalf("frame %s, want %s", f, want)
		}
		call := func(src, dst uint32, private bool) {
			r.e.mu.Lock()
			defer r.e.mu.Unlock()
			c := r.e.chans["rf:2"]
			r.e.startCallLocked(c, Burst{Channel: "rf:2", Origin: "rf", StreamID: src, At: time.Now()}, src, dst, private, false)
			r.e.endCallLocked(c, time.Now())
		}
		call(ctlRadio, 9, false)
		call(ctlRadio+1, ctlDispatcher, true)
		if s := r.state(t, cmd.ID); s != "sent" {
			t.Fatalf("%s after unrelated calls", s)
		}
		call(ctlRadio, ctlDispatcher, true)
		if s := r.state(t, cmd.ID); s != "acked" {
			t.Fatalf("%s after the radio called back", s)
		}
	}
}

func TestCSBKTemplateRejects(t *testing.T) {
	for _, f := range []string{"", "9D10", "9D100000TTTTTTTTTTTT", "9D10000031465F314892", "XX100000TTTTTTSSSSSS",
		"9D680000TTTTTTSSSSSS",
		"A410007FSSSSSSTTTTTT", "2410007FSSSSSSTTTTTT", "A410007ESSSSSSTTTTTT", "A41000FFSSSSSSTTTTTT", // must not disguise an inhibit
		"A7100000SSSSSSTTTTTT", "BD100000TTTTTTSSSSSS"} {
		if _, err := ParseCSBKTemplate(f); err == nil {
			t.Errorf("accepted %q", f)
		}
	}
}

func TestUnknownSignallingIsLoggedWhole(t *testing.T) {
	var buf bytes.Buffer
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := New(Config{DispatcherID: ctlDispatcher}, st, nil, slog.New(slog.NewTextHandler(&buf, nil)))
	defer e.Close()
	e.logCSBK(dmr.ParseCSBK([10]byte{0x9D, 0x10, 0, 0x12, 0x31, 0x46, 0x5F, 0x31, 0x48, 0x92}), "rf")
	if s := buf.String(); !strings.Contains(s, "9D10001231465F314892") || !strings.Contains(s, "3229279") {
		t.Fatalf("log %q", s)
	}
}

func (r *rig) ring(src, dst uint32, private, emergency bool, at time.Time) *activeCall {
	c := r.e.chans["rf:2"]
	r.e.startCallLocked(c, Burst{Channel: "rf:2", Origin: "rf", StreamID: src, At: at}, src, dst, private, emergency)
	return c.call
}

func TestMonitorAnswerIsRestricted(t *testing.T) {
	const frame = "9D100012TTTTTTSSSSSS"
	now := time.Now()
	for _, tc := range []struct {
		name          string
		src, dst      uint32
		private, emer bool
		at            time.Time
		want          bool
	}{
		{"answer", ctlRadio, ctlDispatcher, true, false, now, true},
		{"other radio", ctlRadio + 1, ctlDispatcher, true, false, now, false},
		{"group call", ctlRadio, ctlDispatcher, false, false, now, false},
		{"to another radio", ctlRadio, 5, true, false, now, false},
		{"emergency", ctlRadio, ctlDispatcher, true, true, now, false},
		{"much later", ctlRadio, ctlDispatcher, true, false, now.Add(5 * time.Minute), false},
	} {
		for _, via := range []string{"sent", "heard"} {
			r := ctlRig(t, frame)
			if via == "sent" {
				if _, err := r.e.SendCommand("remote_monitor", ctlRadio, nil, "op"); err != nil {
					t.Fatal(err)
				}
			} else {
				r.hearFrom(t, "network", "9d10001231465f314892") // the hub's dispatcher has our ID
			}
			r.e.mu.Lock()
			ac := r.ring(tc.src, tc.dst, tc.private, tc.emer, tc.at)
			id, got := ac.rec.ID, ac.rec.Restricted && ac.restricted.Load()
			r.e.endCallLocked(r.e.chans["rf:2"], tc.at)
			r.e.mu.Unlock()
			saved, _ := r.st.Call(id)
			if got != tc.want || saved.Restricted != tc.want || (len(r.e.LastHeard(9)) == 0) != tc.want {
				t.Errorf("%s, request %s: restricted %v, saved %v", tc.name, via, got, saved.Restricted)
			}
		}
	}
}

func TestRestrictedCallContinuesAndEmergencyLiftsIt(t *testing.T) {
	r := ctlRig(t, "9D100012TTTTTTSSSSSS")
	r.hearFrom(t, "network", "9d10001231465f314892")
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	c, now := r.e.chans["rf:2"], time.Now()
	r.ring(ctlRadio, ctlDispatcher, true, false, now.Add(50*time.Second))
	r.e.endCallLocked(c, now.Add(100*time.Second))
	ac := r.ring(ctlRadio, ctlDispatcher, true, false, now.Add(103*time.Second)) // after a dropout
	if !ac.rec.Restricted {
		t.Fatal("continued call not restricted")
	}
	ac.rec.Emergency = true
	r.e.restrictLocked(ac)
	if ac.rec.Restricted || ac.restricted.Load() {
		t.Fatal("emergency hidden")
	}
}

func TestMonitorRequestsOfOthers(t *testing.T) {
	r := ctlRig(t, "9D100012TTTTTTSSSSSS")
	restricted := func(dst uint32) bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		ac := r.ring(ctlRadio, dst, true, false, time.Now())
		defer r.e.endCallLocked(r.e.chans["rf:2"], time.Now())
		return ac.rec.Restricted
	}
	r.hear(t, "9d10001231465f314892") // our ID, but from a radio
	if restricted(ctlDispatcher) {
		t.Fatal("a request with a borrowed ID hides calls")
	}
	if _, err := r.e.SendCommand("remote_monitor", ctlRadio, nil, "op"); err != nil {
		t.Fatal(err)
	}
	r.hear(t, "9d10001231465f000007") // another supervisor asks as well
	if !restricted(ctlDispatcher) || !restricted(7) {
		t.Fatal("a second request displaced the first")
	}
}
