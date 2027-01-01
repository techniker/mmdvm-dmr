package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

func TestDeleteAllCalls(t *testing.T) {
	r := newRig(t, 2360)
	now := time.Now()
	file := func(id string) string { return filepath.Join(r.st.RecordingsDir(), id+".ambe") }
	add := func(id string, audio bool) {
		c := &model.Call{ID: id, Src: 1001, Dst: 9, Type: "group", Start: now, Tags: []string{"keep"}}
		if audio {
			c.AudioPath, c.Frames = id+".ambe", 5
			for _, f := range []string{file(id), file(id) + ".wav"} {
				if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := r.st.SaveCall(c); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 450 { // more than two batches, all with the same start time
		add(fmt.Sprintf("c%03d", i), i%3 != 0)
	}
	add("live", true)
	r.e.mu.Lock()
	for _, c := range r.e.chans {
		c.call = &activeCall{rec: &model.Call{ID: "live"}}
		break
	}
	r.e.mu.Unlock()
	defer func() {
		r.e.mu.Lock()
		for _, c := range r.e.chans {
			c.call = nil
		}
		r.e.mu.Unlock()
	}()

	// Pages neither lose nor repeat calls that started together.
	seen, before := map[string]bool{}, ""
	for {
		l, err := r.st.Calls(store.CallQuery{Limit: 100, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range l {
			if seen[c.ID] {
				t.Fatalf("%s twice", c.ID)
			}
			seen[c.ID], before = true, c.ID
		}
		if len(l) < 100 {
			break
		}
	}
	if len(seen) != 451 {
		t.Fatalf("paged through %d calls", len(seen))
	}

	if n, err := r.e.DeleteAllCalls(true, "op"); n != 300 || err != nil {
		t.Fatalf("recordings: %d %v", n, err)
	}
	if c, rec, _ := r.st.CallCounts(); c != 451 || rec != 1 {
		t.Fatalf("%d calls, %d recordings", c, rec)
	}
	if c, ok := r.st.Call("c001"); !ok || c.HasAudio || len(c.Tags) != 1 {
		t.Fatalf("call %+v", c)
	}
	if n, err := r.e.DeleteAllCalls(false, "op"); n != 450 || err != nil {
		t.Fatalf("calls: %d %v", n, err)
	}
	if _, ok := r.st.Call("live"); !ok {
		t.Fatal("call in progress deleted")
	}
	l, _ := filepath.Glob(filepath.Join(r.st.RecordingsDir(), "*.ambe*"))
	if len(l) != 2 {
		t.Fatalf("files left: %v", l)
	}
}
