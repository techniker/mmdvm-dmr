package mqtt

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

type fakeSpeaker struct {
	mu   sync.Mutex
	reqs []announce.PlayRequest
	stop bool
	err  error
}

func (f *fakeSpeaker) Play(r announce.PlayRequest, _ string) (announce.Playout, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	err := f.err
	f.mu.Unlock()
	if err == nil {
		r.Notify("onair", nil)
		r.Notify("done", nil)
	}
	return announce.Playout{}, err
}
func (f *fakeSpeaker) Active() []announce.Playout { return nil }
func (f *fakeSpeaker) Stop(string) error          { f.stop = true; return nil }
func (f *fakeSpeaker) Schedule() announce.Config  { return announce.Config{Channel: "rf:2"} }

type sent struct {
	topic    string
	retained bool
	body     string
}

type rig struct {
	t   *testing.T
	b   *Bridge
	e   *engine.Engine
	st  *store.Store
	sp  *fakeSpeaker
	mu  sync.Mutex
	out []sent
}

func newRig(t *testing.T) *rig {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Config{DispatcherID: 2360, DataPreambles: 1, Talkgroups: []model.Talkgroup{{ID: 9, Slot: 1}}}, st, vocoder.NewPool(nil, 1, nil), nil)
	for _, s := range []uint8{2, 1} {
		e.AddChannel(engine.ChannelSpec{ID: "rf:" + string('0'+rune(s)), Slot: s, Send: func(engine.Burst) error { return nil }})
	}
	r := &rig{t: t, e: e, st: st, sp: &fakeSpeaker{}}
	r.b = New(e, r.sp, func() Config { return Config{} }, nil)
	r.b.attach("dmr", func(topic string, retained bool, p []byte) {
		r.mu.Lock()
		r.out = append(r.out, sent{topic, retained, string(p)})
		r.mu.Unlock()
	})
	ev := e.Subscribe()
	go func() {
		for x := range ev {
			r.b.event(x)
		}
	}()
	t.Cleanup(func() { e.Unsubscribe(ev); e.Close(); st.Close() })
	return r
}

// result waits for an answer with the given request name and state.
func (r *rig) result(topic, req, state string) result {
	r.t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		r.mu.Lock()
		for _, s := range r.out {
			var x result
			if s.topic == topic && json.Unmarshal([]byte(s.body), &x) == nil && x.Request == req && x.State == state {
				if s.retained {
					r.t.Errorf("result is retained: %+v", s)
				}
				r.mu.Unlock()
				return x
			}
		}
		r.mu.Unlock()
	}
	r.t.Fatalf("no %s/%s on %s, got %+v", req, state, topic, r.out)
	return result{}
}

func TestMessageAndAlert(t *testing.T) {
	r := newRig(t)
	r.b.handle("dmr/radio/1001/send/message", []byte(`{"text":"Hallo","ref":"a1"}`))
	if x := r.result("dmr/radio/1001/result", "message", "sent"); x.Ref != "a1" || x.ID == "" {
		t.Errorf("result %+v", x)
	}
	l, _ := r.st.Messages(1001, nil, 10)
	if len(l) != 1 || l[0].Text != "Hallo" || l[0].Group || l[0].Dispatcher != "mqtt" {
		t.Errorf("stored %+v", l)
	}
	r.b.event(model.Event{Type: "message", Data: model.Message{ID: l[0].ID, Direction: "out", State: "delivered"}})
	r.result("dmr/radio/1001/result", "message", "delivered")
	r.b.handle("dmr/talkgroup/9/send/message", []byte("an alle"))
	r.result("dmr/talkgroup/9/result", "message", "delivered")
	r.b.handle("dmr/radio/1001/send/alert", nil)
	r.result("dmr/radio/1001/result", "alert", "sent")
}

func TestRefused(t *testing.T) {
	r := newRig(t)
	for what, payload := range map[string]string{"message": "", "inhibit": "", "remote_monitor": "", "speech": strings.Repeat("ä", maxSpoken+1)} {
		r.b.handle("dmr/radio/1001/send/"+what, []byte(payload))
		if x := r.result("dmr/radio/1001/result", what, "failed"); x.Error == "" {
			t.Errorf("%s: %+v", what, x)
		}
	}
	r.b.handle("dmr/talkgroup/9/send/alert", nil)
	r.result("dmr/talkgroup/9/result", "alert", "failed")
	n := len(r.out)
	for _, topic := range []string{"dmr/radio/0/get", "dmr/radio/16777216/get", "dmr/radio/x/send/message", "dmr/radio"} {
		r.b.handle(topic, []byte("x"))
	}
	if cmds, _ := r.st.Commands(10); len(cmds) != 0 || len(r.out) != n {
		t.Errorf("commands %+v, out %+v", cmds, r.out[n:])
	}
}

func TestGet(t *testing.T) {
	r := newRig(t)
	_ = r.st.UpdateDirectory(model.Subscriber{ID: 1001, Callsign: "NORTH 1"})
	r.b.handle("dmr/radio/1001/get", []byte("callsign"))
	if x := r.result("dmr/radio/1001/result", "callsign", "ok"); x.Result != "NORTH 1" {
		t.Errorf("%+v", x)
	}
	r.b.handle("dmr/radio/1001/get", nil)
	r.result("dmr/radio/1001/result", "state", "ok")
	for _, p := range []string{"online", "position", "battery"} {
		r.result("dmr/radio/1001/result", p, "sent")
	}
	r.b.handle("dmr/radio/1001/get", []byte("shoe size"))
	r.result("dmr/radio/1001/result", "shoe size", "failed")
}

func TestSpeech(t *testing.T) {
	r := newRig(t)
	r.st.Seen(1001, "rf:1", time.Now())
	r.b.handle("dmr/radio/1001/send/speech", []byte("Bitte melden"))
	r.result("dmr/radio/1001/result", "speech", "done")
	r.b.handle("dmr/talkgroup/9/send/speech", []byte("Achtung"))
	r.result("dmr/talkgroup/9/result", "speech", "done")
	r.b.handle("dmr/talkgroup/77/send/speech", []byte("Achtung"))
	r.result("dmr/talkgroup/77/result", "speech", "done")
	r.sp.mu.Lock()
	defer r.sp.mu.Unlock()
	want := []announce.PlayRequest{{Text: "Bitte melden", Channel: "rf:1", Dst: 1001}, {Text: "Achtung", Channel: "rf:1", Dst: 9, Group: true}, {Text: "Achtung", Channel: "rf:2", Dst: 77, Group: true}}
	for i, w := range want {
		g := r.sp.reqs[i]
		if g.Text != w.Text || g.Channel != w.Channel || g.Dst != w.Dst || g.Group != w.Group {
			t.Errorf("request %d: %+v", i, g)
		}
	}
	r.sp.err = errors.New("no voice")
	r.sp.mu.Unlock()
	r.b.handle("dmr/radio/1002/send/speech", []byte("x"))
	r.result("dmr/radio/1002/result", "speech", "failed")
	r.b.handle("dmr/speech/stop", nil)
	r.sp.mu.Lock()
	if !r.sp.stop {
		t.Error("not stopped")
	}
}

// Remote monitor calls stay on the node; incoming traffic goes out.
func TestEvents(t *testing.T) {
	r := newRig(t)
	for _, ev := range []model.Event{
		{Type: "call_end", Data: model.Call{Src: 7, Restricted: true}},
		{Type: "call_end", Data: model.Call{Src: 2360, Origin: "dispatcher"}},
		{Type: "call_start", Data: model.Call{Src: 7}},
		{Type: "command", Data: model.Command{ID: "x", Type: "remote_monitor", Target: 7, State: "acked"}},
		{Type: "message", Data: model.Message{ID: "y", Direction: "out", Dst: 7, State: "delivered"}},
	} {
		r.b.event(ev)
	}
	if len(r.out) != 0 {
		t.Fatalf("published %+v", r.out)
	}
	r.b.event(model.Event{Type: "message", Data: model.Message{Direction: "in", Src: 7, Text: "hi"}})
	r.b.event(model.Event{Type: "message", Data: model.Message{Direction: "in", Kind: "alert", Src: 7}})
	r.b.event(model.Event{Type: "call_end", Data: model.Call{Src: 7, Origin: "rf"}})
	r.b.event(model.Event{Type: "emergency", Data: model.Emergency{Radio: 7, State: "active"}})
	r.b.event(model.Event{Type: "subscribers_deleted", Data: []uint32{7}})
	got := []string{}
	for _, s := range r.out {
		f := ""
		if s.retained {
			f = " retained"
		}
		if s.body == "" {
			f += " empty"
		}
		got = append(got, s.topic+f)
	}
	want := "dmr/radio/7/message, dmr/radio/7/alert, dmr/radio/7/call retained, dmr/radio/7/emergency retained, " +
		"dmr/radio/7/state retained empty, dmr/radio/7/call retained empty, dmr/radio/7/emergency retained empty"
	if strings.Join(got, ", ") != want {
		t.Errorf("got %v", got)
	}
}

func TestConfig(t *testing.T) {
	for broker, want := range map[string]string{"broker": "tcp://broker:1883", "ssl://b": "ssl://b:8883", "tcp://b:99": "tcp://b:99", "wss://b/mqtt": "wss://b/mqtt"} {
		if u, err := brokerURL(broker); err != nil || u.String() != want {
			t.Errorf("%s: %v %v", broker, u, err)
		}
	}
	for _, c := range []Config{{Broker: "", Topic: "dmr"}, {Broker: "http://b", Topic: "dmr"}, {Broker: "tcp://u:p@b", Topic: "dmr"}, {Broker: "b", Topic: "/"}, {Broker: "b", Topic: "a/#"}} {
		c.Enabled = true
		if c.Validate() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if (Config{}).Validate() != nil {
		t.Error("a disabled section must be valid")
	}
}

// Requests do not stay open for good when the connection is lost.
func TestOpenRequestsEndWithTheConnection(t *testing.T) {
	r := newRig(t)
	r.b.handle("dmr/radio/1001/send/message", []byte("Hallo"))
	r.result("dmr/radio/1001/result", "message", "sent")
	r.b.attach("dmr", nil)
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	if len(r.b.refs) != 0 {
		t.Errorf("still open: %v", r.b.refs)
	}
}

// Only radios that are no longer in the directory are cleared.
func TestClearUnknown(t *testing.T) {
	r := newRig(t)
	if err := r.st.UpdateDirectory(model.Subscriber{ID: 1001, Name: "known"}); err != nil {
		t.Fatal(err)
	}
	r.b.clearUnknown([]string{"radio/1001/state", "radio/1002/state", "radio/1002/call", "radio/x/state"})
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.out) != 2 || r.out[0] != (sent{"dmr/radio/1002/state", true, ""}) || r.out[1] != (sent{"dmr/radio/1002/call", true, ""}) {
		t.Errorf("published %+v", r.out)
	}
}
