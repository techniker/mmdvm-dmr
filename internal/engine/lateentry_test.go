package engine

import (
	"math/rand"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// A real call joined late (no voice header) is kept whole: the bursts held
// back while confirming it are replayed into the call.
func TestLateEntryRealCallKept(t *testing.T) {
	r := newRig(t, 9990)
	voiceCall(r.e, 2620001, 262, false, 3, false)
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 {
		t.Fatalf("calls %d", len(calls))
	}
	if c := calls[0]; c.Frames != 18 || c.Src != 2620001 || c.Dst != 262 {
		t.Fatalf("late entry call %+v", c)
	}
}

// A false sync on noise (one sync match, then the hat's 12 flywheel frames
// of noise) does not become a call.
func TestNoiseSyncIsNotACall(t *testing.T) {
	r := newRig(t, 9990)
	rng := rand.New(rand.NewSource(1))
	now := time.Now()
	for i := 0; i < 13; i++ {
		b := Burst{Channel: "rf:2", StreamID: 99, Origin: "rf", At: now.Add(time.Duration(i) * 60 * time.Millisecond), RSSI: -95}
		rng.Read(b.Data[:])
		b.DT, b.VSeq = dmr.DTVoice, uint8(i%6)
		if i%6 == 0 {
			b.DT = dmr.DTVoiceSync // the hat marks every sixth burst as sync while counting
		}
		if i == 0 {
			dmr.SetSync(b.Data[:], dmr.SyncTDMA2Voice) // the one false match
		}
		r.e.Observe(b)
	}
	waitFor(t, "noise dropped", func() bool { return r.e.NoiseBursts() == 1 })
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 0 {
		t.Fatalf("noise became a call: %+v", calls[0])
	}
}
