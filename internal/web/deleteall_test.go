package web

import (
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

func TestDeleteAllIsGuarded(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	srv := New(e, statusNode{}, fstest.MapFS{"index.html": {Data: []byte("x")}}, nil)
	if err := st.SaveCall(&model.Call{ID: "c1", Src: 1001, Dst: 9, Type: "group", Start: time.Now()}); err != nil {
		t.Fatal(err)
	}
	const all = `{"confirm":"DELETE","keepCalls":false}`
	for _, x := range []struct {
		role, body string
		code       int
	}{
		{"viewer", all, 403}, {"dispatcher", all, 403},
		{"admin", `{}`, 400}, {"admin", `{"confirm":"delete","keepCalls":false}`, 400}, {"admin", `{"confirm":"DELETE"}`, 400},
		{"admin", all, 200},
	} {
		if err := st.PutUser(x.role, "secret-pass", x.role); err != nil {
			t.Fatal(err)
		}
		if _, ok := st.Call("c1"); !ok {
			t.Fatalf("deleted before %+v", x)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"`+x.role+`","password":"secret-pass"}`)))
		r := httptest.NewRequest("POST", "/api/calls/delete-all", strings.NewReader(x.body))
		r.AddCookie(w.Result().Cookies()[0])
		w = httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != x.code {
			t.Errorf("%+v: %d %s", x, w.Code, w.Body)
		}
	}
	if _, ok := st.Call("c1"); ok {
		t.Error("not deleted")
	}
}
