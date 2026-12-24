package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// Disabling and listening in are for administrators only.
func TestControlCommandsNeedAdmin(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, fakeNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	for role, want := range map[string]int{"viewer": 403, "dispatcher": 403, "admin": 400} { // 400: no dispatcher ID set
		if err := st.PutUser(role, "secret-pass", role); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"`+role+`","password":"secret-pass"}`)))
		if w.Code != 200 {
			t.Fatalf("login %s: %d %s", role, w.Code, w.Body)
		}
		ck := w.Result().Cookies()[0]
		for _, typ := range []string{"inhibit", "uninhibit", "remote_monitor"} {
			r := httptest.NewRequest("POST", "/api/commands", strings.NewReader(`{"type":"`+typ+`","target":1001}`))
			r.AddCookie(ck)
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, r)
			if w.Code != want {
				t.Errorf("%s as %s: %d %s", typ, role, w.Code, w.Body)
			}
		}
	}
}
