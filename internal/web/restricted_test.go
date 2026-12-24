package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

type statusNode struct{ fakeNode }

func (statusNode) PublicDashboard() bool { return true }
func (statusNode) Peers() []model.Peer   { return nil }

func TestRestrictedCallsAreForAdminsOnly(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, statusNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	for _, c := range []model.Call{
		{ID: "secretcall", Src: 1001, Dst: 1, Type: "private", Start: time.Now(), Frames: 5, AudioPath: "x.ambe", Restricted: true},
		{ID: "normalcall", Src: 1002, Dst: 9, Type: "group", Start: time.Now()},
	} {
		if err := st.SaveCall(&c); err != nil {
			t.Fatal(err)
		}
	}
	st.SaveCommand(model.Command{ID: "secretcmd", Type: "remote_monitor", Target: 1001, TS: time.Now()})
	st.SaveCommand(model.Command{ID: "normalcmd", Type: "radio_check", Target: 1001, TS: time.Now()})

	do := func(ck *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if b := do(nil, "GET", "/api/public/status", "").Body.String(); strings.Contains(b, "1001") || !strings.Contains(b, "1002") ||
		!strings.Contains(b, `"callsToday":1`) {
		t.Errorf("public status: %s", b)
	}
	for _, role := range []string{"viewer", "dispatcher", "admin"} { // admin last: it deletes
		admin := role == "admin"
		if err := st.PutUser(role, "secret-pass", role); err != nil {
			t.Fatal(err)
		}
		ck := do(nil, "POST", "/api/login", `{"username":"`+role+`","password":"secret-pass"}`).Result().Cookies()[0]
		for path, id := range map[string]string{"/api/calls": "call", "/api/commands": "cmd"} {
			b := do(ck, "GET", path, "").Body.String()
			if strings.Contains(b, "secret"+id) != admin || !strings.Contains(b, "normal"+id) {
				t.Errorf("%s as %s: %s", path, role, b)
			}
		}
		if c := do(ck, "GET", "/api/calls/secretcall", "").Code; (c == 200) != admin {
			t.Errorf("call as %s: %d", role, c)
		}
		// 503: found, but there is no vocoder here.
		if c := do(ck, "GET", "/api/calls/secretcall/audio.wav", "").Code; c != map[bool]int{true: 503, false: 404}[admin] {
			t.Errorf("recording as %s: %d", role, c)
		}
		if c := do(ck, "PUT", "/api/calls/secretcall", `{"notes":"n"}`).Code; (c == 200) != admin {
			t.Errorf("edit as %s: %d", role, c)
		}
		do(ck, "POST", "/api/calls/delete", `{"ids":["secretcall"]}`)
		if _, ok := st.Call("secretcall"); ok == admin {
			t.Errorf("delete as %s: still there %v", role, ok)
		}
	}
}

func TestRestrictedEvents(t *testing.T) {
	secret := model.Call{ID: "a", Restricted: true}
	for _, typ := range []string{"call_start", "call_end"} {
		if _, ok := visibleEvent(model.Event{Type: typ, Data: secret}); ok {
			t.Errorf("%s passed", typ)
		}
	}
	ev, ok := visibleEvent(model.Event{Type: "call_update", Data: secret})
	if ids, _ := ev.Data.([]string); !ok || ev.Type != "calls_deleted" || len(ids) != 1 {
		t.Errorf("update: %+v", ev)
	}
	ev, ok = visibleEvent(model.Event{Type: "channel", Data: model.Channel{State: "rx", Call: &model.CallInfo{Restricted: true}}})
	if c := ev.Data.(model.Channel); !ok || c.Call != nil || c.State != "rx" {
		t.Errorf("channel: %+v", ev)
	}
	if _, ok := visibleEvent(model.Event{Type: "command", Data: model.Command{Type: "remote_monitor"}}); ok {
		t.Error("command passed")
	}
	for _, ev := range []model.Event{{Type: "call_start", Data: model.Call{ID: "b"}}, {Type: "command", Data: model.Command{Type: "locate"}},
		{Type: "channel", Data: model.Channel{Call: &model.CallInfo{}}}} {
		if _, ok := visibleEvent(ev); !ok {
			t.Errorf("%s held back", ev.Type)
		}
	}
}
