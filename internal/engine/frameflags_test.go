package engine

import (
	"context"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

func callTx(e *Engine, ch string) *pttSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.chans[ch]; c != nil && c.call != nil {
		return c.call.tx
	}
	return nil
}

func TestLiveAudioOriginTagging(t *testing.T) {
	r := newRig(t, 9990)
	p, err := r.e.RequestPTT("rf:2", "alice", 262, true)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, 160)
	waitFor(t, "ptt call", func() bool {
		p.Audio(pcm)
		time.Sleep(20 * time.Millisecond)
		return callTx(r.e, "rf:2") != nil
	})
	tx := callTx(r.e, "rf:2")
	if tx != p.s || tx.announce {
		t.Fatalf("PTT call not linked to its session")
	}

	l := r.e.AddListener()
	l.SetChannels([]int{0, 1, 2})
	r.e.audio.publish(0, FrameDispatcher, tx, pcm)
	r.e.audio.publish(0, 0, nil, pcm)
	f1, f2 := <-l.C, <-l.C
	if !f1.From(p) || f2.From(p) || f1.From(nil) {
		t.Fatal("From() does not identify the own transmission")
	}
	p.Release()
	<-p.Ended()

	// Announcement on the same channel once alice's hang time is over.
	time.Sleep(300 * time.Millisecond)
	sil := vocoder.Silence()
	frames := make([][9]byte, 30)
	for i := range frames {
		frames[i] = sil
	}
	var seen *pttSession
	done := make(chan error, 1)
	go func() {
		done <- r.e.AnnounceNotify(context.Background(), "rf:2", "Station ID", 262, true, frames, 2*time.Second, nil)
	}()
	waitFor(t, "announcement call", func() bool {
		seen = callTx(r.e, "rf:2")
		return seen != nil && seen != tx
	})
	if !seen.announce {
		t.Fatal("announcement call not marked")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
