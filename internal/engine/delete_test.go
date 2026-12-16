package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/model"
)

func TestDeleteRecords(t *testing.T) {
	r := newRig(t, 2360)
	st := r.st
	now := time.Now()

	// A call with a recording file and its rendered WAV.
	rel := "x/rec1.ambe"
	p := filepath.Join(st.RecordingsDir(), rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("DMRA\x01"), 0o644)
	_ = os.WriteFile(p+".wav", []byte("RIFF"), 0o644)
	c := &model.Call{ID: "c1", Channel: "rf:2", Src: 234219, Dst: 23422, Type: "group", Start: now, AudioPath: rel}
	if err := st.SaveCall(c); err != nil {
		t.Fatal(err)
	}
	if got := r.e.DeleteCalls([]string{"c1", "c1", "missing"}, "op"); len(got) != 1 {
		t.Fatalf("deleted %v", got)
	}
	if _, ok := st.Call("c1"); ok {
		t.Fatal("call still stored")
	}
	for _, f := range []string{p, p + ".wav"} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("%s not removed", f)
		}
	}

	// Directory entry with positions.
	_ = st.UpdateDirectory(model.Subscriber{ID: 234219, Name: "SIX"})
	st.AddPosition(model.Position{ID: 234219, TS: now, Lat: 50, Lon: 8})
	if got := r.e.DeleteSubscribers([]uint32{234219}, "op"); len(got) != 1 {
		t.Fatalf("deleted %v", got)
	}
	if _, ok := st.Subscriber(234219); ok {
		t.Fatal("radio still in directory")
	}
	if ps, _ := st.Positions(234219, now.Add(-time.Hour), 10); len(ps) != 0 {
		t.Fatal("positions kept")
	}

	// Messages: single and whole thread.
	st.SaveMessage(model.Message{ID: "m1", TS: now, Direction: "in", Src: 234219, Dst: 2360, Text: "a"})
	st.SaveMessage(model.Message{ID: "m2", TS: now, Direction: "out", Src: 2360, Dst: 234219, Text: "b"})
	st.SaveMessage(model.Message{ID: "m3", TS: now, Direction: "out", Src: 2360, Dst: 999, Text: "c"})
	if got := r.e.DeleteMessages([]string{"m3"}, "op"); len(got) != 1 {
		t.Fatalf("deleted %v", got)
	}
	if n := r.e.DeleteThread(234219, false, "op"); n != 2 {
		t.Fatalf("thread deleted %d, want 2", n)
	}
	if ms, _ := st.Messages(0, nil, 10); len(ms) != 0 {
		t.Fatalf("%d messages left", len(ms))
	}
}
