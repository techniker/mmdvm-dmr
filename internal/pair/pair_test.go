package pair

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEqual(t *testing.T) {
	for _, typed := range []string{"K7QM-4XPD", "k7qm4xpd", " k7qm 4xpd "} {
		if !Equal(typed, "K7QM-4XPD") {
			t.Errorf("%q refused", typed)
		}
	}
	if Equal("K7QM-4XPE", "K7QM-4XPD") || Equal("", "") || Equal("-", "") {
		t.Error("wrong or empty code accepted")
	}
}

func TestOffer(t *testing.T) {
	var o Offer
	add := func() (Paired, error) { return Paired{ID: 1, Name: "A"}, nil }
	if o.Use("", add) != ErrCode {
		t.Error("used without a code")
	}
	old := o.Start().Code
	code := o.Start().Code
	if o.Use(old, add) != ErrCode {
		t.Error("replaced code accepted")
	}
	if err := o.Use(code, func() (Paired, error) { return Paired{}, errors.New("disk full") }); err == nil || o.Status().Code != code {
		t.Error("a failed pairing used up the code")
	}
	if err := o.Use(code, add); err != nil {
		t.Fatal(err)
	}
	if s := o.Status(); s.Code != "" || s.Paired == nil || s.Paired.ID != 1 {
		t.Errorf("status %+v", s)
	}
	if o.Use(code, add) != ErrCode {
		t.Error("code accepted twice")
	}
	code = o.Start().Code
	o.expires = time.Now().Add(-time.Second)
	if o.Use(code, add) != ErrCode {
		t.Error("expired code accepted")
	}
	code = o.Start().Code
	o.Cancel()
	if o.Use(code, add) != ErrCode {
		t.Error("cancelled code accepted")
	}
}

func TestSplitAddress(t *testing.T) {
	for in, want := range map[string]struct {
		host string
		port int
	}{"hub.example.org": {"hub.example.org", 0}, "10.0.0.1:62031": {"10.0.0.1", 62031}, "fd00::1": {"[fd00::1]", 0}, "[fd00::1]:5": {"[fd00::1]", 5}} {
		if h, p, err := SplitAddress(in); err != nil || h != want.host || p != want.port {
			t.Errorf("%s: %q %d %v", in, h, p, err)
		}
	}
	for _, in := range []string{"", "a b", "host/path", "user@host", "host:0", "host:99999", "-x", "host?x=1"} {
		if h, p, err := SplitAddress(in); err == nil {
			t.Errorf("%q accepted: %q %d", in, h, p)
		}
	}
}

func TestAsk(t *testing.T) {
	answer, status := "", 200
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == 302 {
			http.Redirect(w, r, "/elsewhere", status)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	ask := func(c *http.Client, addr string) (Reply, error) {
		return Ask(context.Background(), c, addr, Request{Code: "x", ID: 1})
	}
	good := `{"name":"Hub","port":62031,"password":"ABCDEFGHJKLMNPQRSTUV"}`
	answer = good
	if r, err := ask(srv.Client(), srv.URL+"/"); err != nil || r.Address != "127.0.0.1" || r.Port != 62031 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := ask(nil, srv.URL); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("unknown certificate: %v", err)
	}
	if _, err := ask(srv.Client(), "http://127.0.0.1"); err == nil {
		t.Error("plain HTTP accepted")
	}
	for _, bad := range []string{`<html>`, `{}`, `{"port":1,"password":"short"}`, `{"port":99999,"password":"ABCDEFGHJKLMNPQRSTUV"}`,
		`{"port":1,"password":"ABCDEFGHJKLMNPQRSTUV","address":"a b"}`} {
		answer = bad
		if r, err := ask(srv.Client(), srv.URL); err == nil {
			t.Errorf("%s accepted: %+v", bad, r)
		}
	}
	answer = good
	for _, status = range []int{302, 403, 404} {
		if _, err := ask(srv.Client(), srv.URL); err == nil {
			t.Errorf("HTTP %d accepted", status)
		}
	}
}
