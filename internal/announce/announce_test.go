package announce

import (
	"sync"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/tts"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

func TestStopEndsPlayoutWithTerminator(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := engine.New(engine.Config{DispatcherID: 2360, HangTime: 100 * time.Millisecond}, st, vocoder.NewPool(nil, 1, nil), nil)
	defer e.Close()
	var mu sync.Mutex
	var sent []dmr.DataType
	e.AddChannel(engine.ChannelSpec{ID: "rf:2", Slot: 2, CC: 1, Send: func(b engine.Burst) error {
		mu.Lock()
		sent = append(sent, b.DT)
		mu.Unlock()
		return nil
	}})
	s := New(e, &tts.Engine{}, t.TempDir(), Defaults, func() string { return "DL0XYZ" }, nil)
	frames := make([][9]byte, 50*30) // 30 s of audio
	for i := range frames {
		frames[i] = vocoder.Silence()
	}
	p := s.start("rf:2", "test", "", 23422, true, "op", 30*time.Second, frames, time.Second)
	time.Sleep(400 * time.Millisecond)
	if a := s.Active(); len(a) != 1 || a[0].State != "onair" {
		t.Fatalf("active %+v", a)
	}
	if err := s.Stop(p.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(s.Active()) != 0 {
		t.Fatal("still active after stop")
	}
	mu.Lock()
	n, last := len(sent), sent[len(sent)-1]
	mu.Unlock()
	if last != dmr.DTTerminatorLC {
		t.Fatalf("last burst %v, want terminator", last)
	}
	if n > 20 {
		t.Fatalf("%d bursts sent: stop came too late", n)
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	after := len(sent)
	mu.Unlock()
	if after != n {
		t.Fatal("bursts sent after stop")
	}
	if l, _ := st.Calls(store.CallQuery{}); len(l) != 1 || l[0].Origin != "dispatcher" {
		t.Fatalf("call log %+v", l)
	}
}
