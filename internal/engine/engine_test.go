package engine

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

type rig struct {
	e    *Engine
	st   *store.Store
	mu   sync.Mutex
	sent []Burst
}

func newRig(t *testing.T, dispatcher uint32) *rig {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := &rig{st: st}
	r.e = New(Config{DispatcherID: dispatcher, HangTime: 200 * time.Millisecond, ARSEnabled: true, DataPreambles: 2},
		st, vocoder.NewPool(nil, 1, nil), nil)
	t.Cleanup(r.e.Close)
	r.e.AddChannel(ChannelSpec{ID: "rf:2", Slot: 2, CC: 1, Send: func(b Burst) error {
		r.mu.Lock()
		r.sent = append(r.sent, b)
		r.mu.Unlock()
		return nil
	}})
	return r
}

func (r *rig) take() []Burst {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.sent
	r.sent = nil
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// voiceCall feeds a complete group call as received from RF.
func voiceCall(e *Engine, src, dst uint32, emergency bool, superframes int, withHeader bool) {
	lc := dmr.LC{FLCO: dmr.FLCOGroup, Src: src, Dst: dst}
	if emergency {
		lc.Options = 0x80
	}
	tx := dmr.NewVoiceTx(lc, 1, true)
	stream := uint32(77)
	now := time.Now()
	if withHeader {
		for _, h := range tx.Header() {
			b := Burst{Channel: "rf:2", DT: dmr.DTVoiceLCHeader, StreamID: stream, Origin: "rf", At: now}
			copy(b.Data[:], h)
			e.Observe(b)
		}
	}
	sil := vocoder.Silence()
	for i := 0; i < superframes*6; i++ {
		data := tx.Next([3][9]byte{sil, sil, sil})
		b := Burst{Channel: "rf:2", StreamID: stream, VSeq: tx.Seq(), Origin: "rf", At: now.Add(time.Duration(i) * 60 * time.Millisecond)}
		if !withHeader {
			b.Src, b.Dst = 0, 0
		}
		b.DT = dmr.DTVoice
		if tx.Seq() == 0 {
			b.DT = dmr.DTVoiceSync
		}
		copy(b.Data[:], data)
		e.Observe(b)
	}
	b := Burst{Channel: "rf:2", DT: dmr.DTTerminatorLC, StreamID: stream, Origin: "rf", At: now.Add(time.Duration(superframes*6) * 60 * time.Millisecond)}
	copy(b.Data[:], tx.Terminator())
	e.Observe(b)
}

func TestVoiceCallRecordedWithMetadata(t *testing.T) {
	r := newRig(t, 9990)
	ev := r.e.Subscribe()
	voiceCall(r.e, 2620001, 262, false, 3, true)
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 {
		t.Fatalf("calls %d", len(calls))
	}
	c := calls[0]
	if c.Src != 2620001 || c.Dst != 262 || c.Type != "group" || c.Frames != 18 || !c.HasAudio || c.End == nil {
		t.Fatalf("call %+v", c)
	}
	if c.BER == nil || *c.BER != 0 {
		t.Fatalf("BER %v", c.BER)
	}
	fi, err := os.Stat(filepath.Join(r.st.RecordingsDir(), c.AudioPath))
	if err != nil || fi.Size() != int64(5+18*31) {
		t.Fatalf("recording %v size %d", err, fi.Size())
	}
	got := map[string]bool{}
	for len(ev) > 0 {
		got[(<-ev).Type] = true
	}
	if !got["call_start"] || !got["call_end"] || !got["channel"] {
		t.Fatalf("events %v", got)
	}
	waitFor(t, "hang to idle", func() bool { return r.e.Channels()[0].State == "idle" })
}

func TestLateEntryUsesEmbeddedLC(t *testing.T) {
	r := newRig(t, 9990)
	voiceCall(r.e, 2620002, 91, false, 2, false)
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 || calls[0].Src != 2620002 || calls[0].Dst != 91 {
		t.Fatalf("late entry %+v", calls)
	}
}

func TestEmergencyCallLatchesAndClears(t *testing.T) {
	r := newRig(t, 9990)
	voiceCall(r.e, 2620003, 262, true, 1, true)
	em, ok := r.e.ActiveEmergency()
	if !ok || em.Radio != 2620003 || em.Kind != "call" {
		t.Fatalf("emergency %+v %v", em, ok)
	}
	if _, err := r.e.AckEmergency(em.ID, "op"); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.e.ActiveEmergency(); e.State != "acked" {
		t.Fatalf("state %s", e.State)
	}
	if _, err := r.e.ClearEmergency(em.ID, "op"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.e.ActiveEmergency(); ok {
		t.Fatal("still active")
	}
}

func TestEmergencyAlarmCSBK(t *testing.T) {
	r := newRig(t, 9990)
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = csbkCallEmergency
	cs.FID = fidMotorola
	put24(cs.Data[2:], 262)
	put24(cs.Data[5:], 2620004)
	b := Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: "rf"}
	dmr.EncodeCSBK(cs, b.Data[:])
	r.e.Observe(b)
	if em, ok := r.e.ActiveEmergency(); !ok || em.Radio != 2620004 || em.Kind != "alarm" {
		t.Fatalf("alarm %+v", em)
	}
}

// relay feeds everything engine a transmitted into engine b as RF.
func relay(a, b *rig) int {
	n := 0
	for _, x := range a.take() {
		x.Origin, x.Channel = "rf", "rf:2"
		b.e.Observe(x)
		n++
	}
	return n
}

func TestTextMessageRoundTrip(t *testing.T) {
	disp := newRig(t, 9990)
	radio := newRig(t, 2620005) // stands in for the radio's data stack
	evs := radio.e.Subscribe()
	msg, err := disp.e.SendMessage(2620005, false, "Einsatz Halle 3 – bitte melden", "op")
	if err != nil || msg.State != "sent" {
		t.Fatalf("send %+v %v", msg, err)
	}
	if n := relay(disp, radio); n != 2+1+len(splitBlocks(t)) && n < 4 {
		t.Fatalf("bursts %d", n)
	}
	var in *model.Message
	for len(evs) > 0 {
		ev := <-evs
		if m, ok := ev.Data.(model.Message); ok && ev.Type == "message" {
			in = &m
		}
	}
	if in == nil || in.Text != "Einsatz Halle 3 – bitte melden" || in.Src != 9990 {
		t.Fatalf("inbound %+v", in)
	}
	// The receiving side acknowledges with a TMS ack; feed it back.
	waitFor(t, "delivered", func() bool {
		relay(radio, disp)
		ms, _ := disp.st.Messages(2620005, nil, 5)
		return len(ms) == 1 && ms[0].State == "delivered"
	})
}

func splitBlocks(t *testing.T) [][]byte {
	_, b := dmrdata.Segment(make([]byte, 100), dmrdata.Rate12, false)
	return b
}

func TestLRRPPositionFromRadio(t *testing.T) {
	disp := newRig(t, 9990)
	radio := newRig(t, 2620006)
	// Radio side sends an LRRP immediate response with a position.
	radio.e.mu.Lock()
	c := radio.e.chans["rf:2"]
	payload := lrrpFixture(t)
	radio.e.sendUDPLocked(c, 9990, false, portLRRP, payload)
	radio.e.mu.Unlock()
	relay(radio, disp)
	waitFor(t, "position", func() bool {
		ps, _ := disp.st.Positions(2620006, time.Now().Add(-time.Hour*24*365*30), 5)
		return len(ps) == 1
	})
}

func lrrpFixture(t *testing.T) []byte {
	// Captured immediate location response (ok-dmrlib sample): 12.345345 / 24.668866.
	b, _ := hex.DecodeString("071A22042468ACE0341F4DBC778051118ECD8D118AD47B00636C0006")
	return b
}

func TestARSRegistrationIsAcknowledged(t *testing.T) {
	disp := newRig(t, 9990)
	radio := newRig(t, 2620007)
	radio.e.mu.Lock()
	c := radio.e.chans["rf:2"]
	// ARS registration as sent by MOTOTRBO radios (from ok-dmrlib samples).
	reg, _ := hex.DecodeString("0007F0200231310000")
	radio.e.sendUDPLocked(c, 9990, false, portARS, reg)
	radio.e.mu.Unlock()
	relay(radio, disp)
	if sub, ok := disp.st.Subscriber(2620007); !ok || !sub.Online {
		t.Fatalf("radio not online: %+v", sub)
	}
	if out := disp.take(); len(out) == 0 {
		t.Fatal("no ARS ack transmitted")
	}
}

func TestPTTArbitration(t *testing.T) {
	r := newRig(t, 9990)
	p, err := r.e.RequestPTT("rf:2", "alice", 262, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.RequestPTT("rf:2", "bob", 262, true); err != ErrBusy {
		t.Fatalf("second PTT must be refused, got %v", err)
	}
	pcm := make([]int16, 160)
	for i := 0; i < 20; i++ {
		p.Audio(pcm)
		time.Sleep(20 * time.Millisecond)
	}
	p.Release()
	select {
	case reason := <-p.Ended():
		if reason != "released" {
			t.Fatalf("reason %s", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ptt did not end")
	}
	out := r.take()
	if len(out) < 3+3 || out[0].DT != dmr.DTVoiceLCHeader || out[len(out)-1].DT != dmr.DTTerminatorLC {
		t.Fatalf("transmission shape: %d bursts", len(out))
	}
	if lc, ok := dmr.DecodeFullLC(out[0].Data[:], dmr.DTVoiceLCHeader); !ok || lc.Src != 9990 || lc.Dst != 262 {
		t.Fatalf("header LC %+v %v", lc, ok)
	}
	// alice may key again during her own hang time, bob may not.
	if _, err := r.e.RequestPTT("rf:2", "bob", 262, true); err != ErrBusy {
		t.Fatalf("bob during alice's hang: %v", err)
	}
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 || calls[0].Origin != "dispatcher" || calls[0].Dispatcher != "alice" {
		t.Fatalf("dispatcher call %+v", calls)
	}
}

func TestCompetingStreamsDoNotFragmentCalls(t *testing.T) {
	r := newRig(t, 9990)
	mk := func(src uint32, stream uint32) *dmr.VoiceTx {
		return dmr.NewVoiceTx(dmr.LC{FLCO: dmr.FLCOGroup, Src: src, Dst: 9}, 1, true)
	}
	a, b := mk(2620101, 1), mk(2620103, 2)
	now := time.Now()
	sil := vocoder.Silence()
	feed := func(tx *dmr.VoiceTx, stream uint32, at time.Time, hdr bool) {
		if hdr {
			for _, h := range tx.Header() {
				x := Burst{Channel: "rf:2", DT: dmr.DTVoiceLCHeader, StreamID: stream, Origin: "network", At: at}
				copy(x.Data[:], h)
				r.e.Observe(x)
			}
			return
		}
		d := tx.Next([3][9]byte{sil, sil, sil})
		x := Burst{Channel: "rf:2", DT: dmr.DTVoice, VSeq: tx.Seq(), StreamID: stream, Origin: "network", At: at}
		if tx.Seq() == 0 {
			x.DT = dmr.DTVoiceSync
		}
		copy(x.Data[:], d)
		r.e.Observe(x)
	}
	feed(a, 1, now, true)
	feed(b, 2, now, true)
	for i := 0; i < 30; i++ {
		at := now.Add(time.Duration(i) * 60 * time.Millisecond)
		feed(a, 1, at, false)
		feed(b, 2, at.Add(30*time.Millisecond), false)
	}
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 || calls[0].Src != 2620101 {
		t.Fatalf("want one call from the first stream, got %d: %+v", len(calls), calls)
	}
}

func TestIMPRESBatteryExchange(t *testing.T) {
	disp := newRig(t, 9990)
	disp.e.SetConfig(Config{DispatcherID: 9990, HangTime: 200 * time.Millisecond, ARSEnabled: true, DataPreambles: 2, BatteryPoll: time.Minute})
	radio := newRig(t, 2620011)
	send := func(payload string) {
		b, _ := hex.DecodeString(payload)
		radio.e.mu.Lock()
		radio.e.sendUDPLocked(radio.e.chans["rf:2"], 9990, false, dmrdata.PortBMS, b)
		radio.e.mu.Unlock()
		relay(radio, disp)
	}
	// Radio registers its battery (captured DP4801e PDU).
	send("02f9d1e119db858795c2d6022f3f082343e3010050")
	out := disp.take()
	if len(out) == 0 {
		t.Fatal("no registration ack / query sent")
	}
	// Radio answers the query.
	send("05529500737a84020050ea0759a90501c827153a6464646464646464646440902100280704802903c0146a01490021001b0011000600050016000d0013001d0028000e0009001800180022002d0048002c00302752d07305210464")
	sub, ok := disp.st.Subscriber(2620011)
	if !ok || sub.Battery == nil || sub.Battery.Percent == nil || *sub.Battery.Percent != 100 || sub.Battery.Status != "ok" {
		t.Fatalf("battery %+v", sub.Battery)
	}
}

func csbkFromHex(t *testing.T, h string) dmr.CSBK {
	t.Helper()
	b, _ := hex.DecodeString(h)
	var raw [10]byte
	copy(raw[:], b)
	// The capture's CRC must equal ours (CRC-CCITT, mask A5A5).
	crc := dmr.CRC16CCITT(b[:10]) ^ 0xA5A5
	if want := uint16(b[10])<<8 | uint16(b[11]); crc != want {
		t.Fatalf("CRC %04x, capture %04x", crc, want)
	}
	return dmr.ParseCSBK(raw)
}

// Radio check between two MOTOTRBO portables (on-air capture):
// request A4 10 00 00 314892 31465F, answer A4 10 00 80 314892 31465F.
func TestRadioCheckMatchesCapture(t *testing.T) {
	r := newRig(t, 0x314892)
	r.e.SetConfig(Config{DispatcherID: 0x314892, HangTime: 200 * time.Millisecond, DataPreambles: 1})
	cmd, err := r.e.SendCommand("radio_check", 0x31465F, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	out := r.take()
	last := out[len(out)-1]
	got, ok := dmr.DecodeCSBK(last.Data[:])
	if !ok {
		t.Fatal("no CSBK")
	}
	gb := got.Bytes()
	if hex.EncodeToString(gb[:]) != "a410000031489231465f" {
		t.Fatalf("request %x", gb)
	}
	ans := Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: "rf"}
	dmr.EncodeCSBK(csbkFromHex(t, "a410008031489231465f7e2a"), ans.Data[:])
	r.e.Observe(ans)
	list, _ := r.st.Commands(5)
	if len(list) == 0 || list[0].ID != cmd.ID || list[0].State != "acked" {
		t.Fatalf("command %+v", list)
	}
}

func TestEmergencyAlarmAcknowledgedOnlyByOperator(t *testing.T) {
	r := newRig(t, 1234567)
	r.e.SetConfig(Config{DispatcherID: 1234567, HangTime: 200 * time.Millisecond, EmergencyAutoAck: true, DataPreambles: 1})
	alarm := func() {
		var cs dmr.CSBK
		cs.LB, cs.Opcode, cs.FID = true, csbkCallEmergency, fidMotorola
		put24(cs.Data[2:], 9)
		put24(cs.Data[5:], 3229842)
		b := Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: "rf"}
		dmr.EncodeCSBK(cs, b.Data[:])
		r.e.Observe(b)
	}
	acks := func() (n int, last dmr.CSBK) {
		for _, x := range r.take() {
			if c, ok := dmr.DecodeCSBK(x.Data[:]); ok && c.Opcode == csbkAck {
				n++
				last = c
			}
		}
		return
	}
	alarm()
	alarm() // radio retries
	if n, _ := acks(); n != 0 {
		t.Fatalf("%d acks sent before the operator acknowledged", n)
	}
	em, ok := r.e.ActiveEmergency()
	if !ok {
		t.Fatal("no emergency")
	}
	if _, err := r.e.AckEmergency(em.ID, "op"); err != nil {
		t.Fatal(err)
	}
	n, ack := acks()
	if n != 1 {
		t.Fatalf("operator ack produced %d on-air acks", n)
	}
	ab := ack.Bytes()
	if hex.EncodeToString(ab[:]) != "a010a70031489212d687" {
		t.Fatalf("ack %x", ab)
	}
	alarm() // a late retry after the operator acknowledged gets the ack again
	if n, _ := acks(); n != 1 {
		t.Fatalf("repeat alarm after ack: %d acks", n)
	}
}

func TestCallAlertBothDirections(t *testing.T) {
	r := newRig(t, 2360)
	r.e.SetConfig(Config{DispatcherID: 2360, HangTime: 200 * time.Millisecond, DataPreambles: 1})
	cmd, err := r.e.SendCommand("call_alert", 234219, nil, "op")
	if err != nil {
		t.Fatal(err)
	}
	out := r.take()
	cs, ok := dmr.DecodeCSBK(out[len(out)-1].Data[:])
	if !ok || cs.Opcode != csbkCallAlert || cs.FID != fidMotorola || cs.Dst() != 234219 || cs.Src() != 2360 {
		t.Fatalf("alert %+v", cs)
	}
	// Radio acknowledges: opcode 0x20, bytes 4-6 caller, 7-9 alerted.
	var ack dmr.CSBK
	ack.LB, ack.Opcode, ack.FID = true, csbkAck, fidMotorola
	ack.Data[0] = 0x9F
	put24(ack.Data[2:], 2360)
	put24(ack.Data[5:], 234219)
	b := Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: "rf"}
	dmr.EncodeCSBK(ack, b.Data[:])
	r.e.Observe(b)
	if l, _ := r.st.Commands(1); len(l) != 1 || l[0].ID != cmd.ID || l[0].State != "acked" {
		t.Fatalf("command %+v", l)
	}
	// Radio pages the dispatcher: an alert message appears and is acknowledged on air.
	var in dmr.CSBK
	in.LB, in.Opcode, in.FID = true, csbkCallAlert, fidMotorola
	put24(in.Data[2:], 2360)
	put24(in.Data[5:], 234219)
	b = Burst{Channel: "rf:2", DT: dmr.DTCSBK, Origin: "rf"}
	dmr.EncodeCSBK(in, b.Data[:])
	r.e.Observe(b)
	ms, _ := r.st.Messages(234219, nil, 5)
	if len(ms) == 0 || ms[0].Kind != "alert" || ms[0].Direction != "in" {
		t.Fatalf("messages %+v", ms)
	}
	var acked bool
	for _, x := range r.take() {
		if c, ok := dmr.DecodeCSBK(x.Data[:]); ok && c.Opcode == csbkAck && c.Dst() == 234219 && c.Src() == 2360 {
			acked = true
		}
	}
	if !acked {
		t.Fatal("inbound alert not acknowledged")
	}
}

func TestDispatcherMayAnswerDuringRadioHang(t *testing.T) {
	r := newRig(t, 9990)
	r.e.SetConfig(Config{DispatcherID: 9990, HangTime: 2 * time.Second, DataPreambles: 1})
	voiceCall(r.e, 2620001, 262, false, 1, true)
	if st := r.e.Channels()[0].State; st != "hang" {
		t.Fatalf("state %s, want hang", st)
	}
	p, err := r.e.RequestPTT("rf:2", "alice", 262, true)
	if err != nil {
		t.Fatalf("reply during radio hang refused: %v", err)
	}
	p.Release()
	<-p.Ended()
}
