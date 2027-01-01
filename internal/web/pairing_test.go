package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/pair"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

type hubNode struct {
	fakeNode
	added *int
}

func (hubNode) Mode() string { return "hub" }
func (n hubNode) AddHotspot(id uint32, name string) (pair.Reply, pair.Paired, error) {
	if id == 0 {
		return pair.Reply{}, pair.Paired{}, errors.New("no DMR ID")
	}
	*n.added++
	return pair.Reply{Port: 62031, Password: pair.NewPassword()}, pair.Paired{ID: id, Name: name}, nil
}

func hubServer(t *testing.T) (*Server, *int, func(method, path, body, remote string, ck *http.Cookie) *httptest.ResponseRecorder) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	t.Cleanup(func() { e.Close(); st.Close() })
	added := new(int)
	srv := New(e, hubNode{added: added}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	return srv, added, func(method, path, body, remote string, ck *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = remote + ":1000"
		if ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
}

func TestHubSetupNeedsCode(t *testing.T) {
	srv, _, do := hubServer(t)
	code := srv.SetupCode()
	if w := do("GET", "/api/info", "", "192.0.2.1", nil).Body.String(); !strings.Contains(w, `"setupCode":true`) || strings.Contains(w, code) {
		t.Fatalf("info: %s", w)
	}
	body := func(c string) string { return `{"username":"anna","password":"long enough","code":"` + c + `"}` }
	for i := range loginTries + 1 {
		want := 403
		if i == loginTries {
			want = 429
		}
		if w := do("POST", "/api/setup", body("AAAA-AAAA"), "192.0.2.1", nil); w.Code != want {
			t.Fatalf("try %d: %d %s", i, w.Code, w.Body)
		}
	}
	if srv.st.UserCount() != 0 {
		t.Fatal("account without the code")
	}
	if w := do("POST", "/api/setup", body(strings.ToLower(code)), "192.0.2.2", nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if srv.SetupCode() != "" || do("POST", "/api/setup", body(code), "192.0.2.2", nil).Code != 409 {
		t.Error("setup possible twice")
	}
}

func TestPairing(t *testing.T) {
	srv, added, do := hubServer(t)
	if w := do("POST", "/api/pairing", "", "192.0.2.1", nil); w.Code != 401 {
		t.Fatalf("code for anonymous: %d", w.Code)
	}
	if w := do("POST", "/api/pair", `{"code":"","id":1}`, "192.0.2.1", nil); w.Code != 403 {
		t.Fatalf("paired without an offer: %d", w.Code)
	}
	w := do("POST", "/api/setup", `{"username":"anna","password":"long enough","code":"`+srv.SetupCode()+`"}`, "192.0.2.1", nil)
	admin := w.Result().Cookies()[0]
	if do("POST", "/api/pairing", "", "192.0.2.1", admin).Code != 200 {
		t.Fatal("no code for the admin")
	}
	code := srv.pairing.Status().Code
	if w := do("POST", "/api/pair", `{"code":"`+code+`","id":0}`, "192.0.2.9", nil); w.Code != 400 || srv.pairing.Status().Code != code {
		t.Errorf("no ID: %d", w.Code)
	}
	for range loginTries {
		do("POST", "/api/pair", `{"code":"AAAA-AAAA","id":1}`, "192.0.2.3", nil)
	}
	if w := do("POST", "/api/pair", `{"code":"`+code+`","id":1}`, "192.0.2.3", nil); w.Code != 429 {
		t.Errorf("guessing not limited: %d", w.Code)
	}
	if w := do("POST", "/api/pair", `{"code":"`+code+`","id":1,"callsign":"DL1ABC"}`, "192.0.2.4", nil); w.Code != 200 || *added != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/pair", `{"code":"`+code+`","id":2}`, "192.0.2.4", nil); w.Code != 403 || *added != 1 {
		t.Errorf("code used twice: %d", w.Code)
	}
	if b := do("GET", "/api/pairing", "", "192.0.2.1", admin).Body.String(); !strings.Contains(b, "DL1ABC") || strings.Contains(b, `"code"`) {
		t.Errorf("status: %s", b)
	}
}
