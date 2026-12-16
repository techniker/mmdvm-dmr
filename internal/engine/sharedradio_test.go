package engine

import (
	"errors"
	"testing"
)

// Both timeslots of a simplex hat share one transmitter: while one slot is
// on air the other is busy; once it is off air (hang time does not count)
// the other slot is free again.
func TestSharedRadioSlotsBlockEachOther(t *testing.T) {
	r := newRig(t, 9990)
	send := func(b Burst) error { return nil }
	r.e.AddChannel(ChannelSpec{ID: "rf:2", Slot: 2, CC: 1, Send: send, Radio: "hat"})
	r.e.AddChannel(ChannelSpec{ID: "rf:1", Slot: 1, CC: 1, Send: send, Radio: "hat"})

	p, err := r.e.RequestPTT("rf:2", "alice", 262, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.RequestPTT("rf:1", "bob", 262, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("slot 1 while slot 2 transmits: err %v, want busy", err)
	}
	if !r.e.Busy("rf:1", "bob") {
		t.Fatal("slot 1 not reported busy while slot 2 transmits")
	}
	p.Release()
	<-p.Ended()
	waitFor(t, "slot 2 off air", func() bool { return !r.e.Busy("rf:1", "bob") })
	q, err := r.e.RequestPTT("rf:1", "bob", 262, true)
	if err != nil {
		t.Fatalf("slot 1 after slot 2 went off air: %v", err)
	}
	q.Release()
	<-q.Ended()

	// Channels on different radios do not affect each other.
	r.e.AddChannel(ChannelSpec{ID: "net:1", Slot: 1, CC: 1, Send: send})
	p, err = r.e.RequestPTT("rf:2", "alice", 262, true) // slot 1 is in hang time, not on air
	if err != nil {
		t.Fatal(err)
	}
	if r.e.Busy("net:1", "bob") {
		t.Fatal("a channel on another radio is blocked")
	}
	p.Release()
}
