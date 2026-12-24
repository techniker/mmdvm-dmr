package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

type fakeNode struct{ Node }

func (fakeNode) Mode() string              { return "edge" }
func (fakeNode) Name() string              { return "test" }
func (fakeNode) Features() map[string]bool { return nil }
func (fakeNode) PublicDashboard() bool     { return false }

func TestDefaultLoginIsLockedUntilPasswordChange(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, fakeNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)

	do := func(method, path, body string, ck *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	login := func() *http.Cookie {
		w := do("POST", "/api/login", `{"username":"admin","password":"admin"}`, nil)
		if w.Code != 200 || len(w.Result().Cookies()) == 0 {
			t.Fatalf("login: %d %s", w.Code, w.Body)
		}
		return w.Result().Cookies()[0]
	}
	mine, other := login(), login()

	if b := do("GET", "/api/info", "", mine).Body.String(); !strings.Contains(b, `"mustChangePassword":true`) {
		t.Fatalf("info: %s", b)
	}
	for _, c := range [][2]string{{"GET", "/api/channels"}, {"GET", "/api/users"}, {"POST", "/api/commands"},
		{"PUT", "/api/users/admin"}, {"POST", "/api/system/reboot"}, {"GET", "/api/audio"}, {"GET", "/api/ws"},
		{"GET", "/api/calls/x/audio.wav"}} {
		if w := do(c[0], c[1], "{}", mine); w.Code != 401 {
			t.Errorf("%s %s = %d, want 401", c[0], c[1], w.Code)
		}
	}
	if w := do("POST", "/api/password", `{"password":"correct horse"}`, nil); w.Code != 401 {
		t.Fatalf("anonymous password change = %d", w.Code)
	}
	for _, bad := range []string{"", "admin"} {
		if w := do("POST", "/api/password", `{"password":"`+bad+`"}`, mine); w.Code != 400 {
			t.Fatalf("password %q = %d, want 400", bad, w.Code)
		}
	}
	if w := do("POST", "/api/password", `{"password":"correct horse"}`, mine); w.Code != 200 {
		t.Fatalf("password change = %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/channels", "", mine); w.Code != 200 {
		t.Fatalf("after change = %d", w.Code)
	}
	if w := do("GET", "/api/channels", "", other); w.Code != 401 {
		t.Fatalf("other session still valid: %d", w.Code)
	}
	if w := do("POST", "/api/password", `{"password":"another one"}`, mine); w.Code != 409 {
		t.Fatalf("second change = %d, want 409", w.Code)
	}
}

func TestPasswordChangeClosesOpenConnections(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.PutUser("operator", "correct horse", "dispatcher"); err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, fakeNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	srv.sessionCheck = 20 * time.Millisecond
	hs := httptest.NewServer(srv)
	defer hs.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sid, err := st.NewSession("operator", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan string, 2)
	for _, path := range []string{"/api/ws", "/api/audio"} {
		c, _, err := websocket.Dial(ctx, hs.URL+path, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"sid=" + sid}}})
		if err != nil {
			t.Fatal(path, err)
		}
		defer c.CloseNow()
		go func() {
			for {
				if _, _, err := c.Read(ctx); err != nil {
					closed <- path
					return
				}
			}
		}()
	}
	select {
	case p := <-closed:
		t.Fatalf("%s closed although the session is valid", p)
	case <-time.After(200 * time.Millisecond):
	}
	if err := st.PutUser("operator", "another horse", "dispatcher"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("connection survived the password change")
		}
	}
}

type publicNode struct {
	fakeNode
	public atomic.Bool
}

func (n *publicNode) PublicDashboard() bool { return n.public.Load() }

func TestPublicDashboardOffClosesAnonymousConnections(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	n := &publicNode{}
	n.public.Store(true)
	srv := New(e, n, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	srv.sessionCheck = 20 * time.Millisecond
	hs := httptest.NewServer(srv)
	defer hs.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, hs.URL+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}()
	select {
	case <-closed:
		t.Fatal("closed while the dashboard is public")
	case <-time.After(200 * time.Millisecond):
	}
	n.public.Store(false)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("anonymous connection survived")
	}
}
