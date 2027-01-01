package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// Cookies of other applications must not get in the way of the session.
func TestSessionCookie(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, statusNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	if err := st.PutUser("admin", "secret-pass", "admin"); err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body, cookies string, https bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookies != "" {
			r.Header.Set("Cookie", cookies)
		}
		if https {
			r.Header.Set("X-Forwarded-Proto", "https")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	login := func(https bool) *http.Cookie {
		return do("POST", "/api/login", `{"username":"admin","password":"secret-pass"}`, "", https).Result().Cookies()[0]
	}
	plain, secure := login(false), login(true)
	if plain.Name != "dmr-sid" || plain.Secure || secure.Name != "__Host-dmr-sid" || !secure.Secure || secure.Path != "/" || secure.Domain != "" {
		t.Fatalf("cookies %v %v", plain, secure)
	}
	for cookies, code := range map[string]int{
		"sid=other; " + secure.Name + "=" + secure.Value:     200,
		"dmr-sid=other; dmr-sid=" + plain.Value:              200,
		"sid=other; sid=" + plain.Value:                      200, // signed in before the update
		"sid=other":                                          401,
		strings.Repeat("sid=x; ", 20) + "sid=" + plain.Value: 401, // not endless lookups
	} {
		if c := do("GET", "/api/calls", "", cookies, false).Code; c != code {
			t.Errorf("%.60s: %d, want %d", cookies, c, code)
		}
	}
	both := "sid=" + plain.Value + "; " + secure.Name + "=" + secure.Value
	do("POST", "/api/logout", "", both, true)
	if c := do("GET", "/api/calls", "", both, true).Code; c != 401 {
		t.Errorf("after logout: %d", c)
	}
}
