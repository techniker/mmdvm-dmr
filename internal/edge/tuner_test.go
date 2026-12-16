package edge

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// The tuner climbs to the offset with the lowest BER from noisy call
// measurements, and stays there.
func TestTunerFindsBestOffset(t *testing.T) {
	for _, opt := range []int{-450, -700, -1000, -300} {
		rng := rand.New(rand.NewSource(int64(-opt)))
		model := func(off int) float64 { // BER %, parabola around the optimum, noisy
			d := float64(off-opt) / 100
			return math.Max(0, 0.15+0.25*d*d+rng.NormFloat64()*0.08)
		}
		tu := newTuner(-700)
		live := -700
		calls := 0
		for ; calls < 200 && tu.state != "settled"; calls++ {
			next, _ := tu.observe(live, model(live), 40+rng.Intn(60))
			live = next
		}
		if tu.state != "settled" {
			t.Fatalf("optimum %d: not settled after %d calls, at %+d", opt, calls, tu.home)
		}
		if abs(tu.home-opt) > 100 {
			t.Fatalf("optimum %d: settled at %+d after %d calls\n%v", opt, tu.home, calls, tu.history)
		}
		t.Logf("optimum %+d Hz: settled at %+d Hz after %d calls", opt, tu.home, calls)
		// Settled: stays put, re-checks neighbours now and then.
		for i := 0; i < 100; i++ {
			live, _ = tu.observe(live, model(live), 60)
		}
		if abs(tu.home-opt) > 100 {
			t.Fatalf("optimum %d: drifted to %+d", opt, tu.home)
		}
	}
}

func TestTunerIgnoresShortCalls(t *testing.T) {
	tu := newTuner(0)
	for i := 0; i < 20; i++ {
		if n, _ := tu.observe(0, 5, 4); n != 0 {
			t.Fatal("short calls must not move the tuner")
		}
	}
}

// A radio whose frequency is far from the one the offset was set for only
// produces garbled fragments; the wide search finds it, the climb refines.
func TestTunerSearchFindsFarRadio(t *testing.T) {
	for _, opt := range []int{1400, -2900, -100} {
		rng := rand.New(rand.NewSource(int64(opt)))
		call := func(off int) (float64, int) {
			d := float64(off-opt) / 100
			if math.Abs(d) > 6 {
				return 15 + rng.Float64()*3, 13 // sync barely held: cut short
			}
			return math.Max(0, 0.15+0.25*d*d+rng.NormFloat64()*0.08), 40 + rng.Intn(60)
		}
		tu := newTuner(-700)
		live, calls := -700, 0
		for ; calls < 300 && !(tu.state == "settled" && abs(tu.home-opt) <= 100); calls++ {
			ber, frames := call(live)
			live, _ = tu.observe(live, ber, frames)
		}
		if abs(tu.home-opt) > 100 {
			t.Fatalf("radio at %+d Hz: tuner at %+d after %d calls\n%v", opt, tu.home, calls, tu.history)
		}
		t.Logf("radio at %+d Hz: found %+d Hz after %d calls", opt, tu.home, calls)
	}
}

// A radio that is merely weak (garbled at every offset) must not drag the
// offset away; repeated searches back off.
func TestTunerSearchKeepsHomeForWeakRadio(t *testing.T) {
	tu := newTuner(-700)
	live := -700
	for i := 0; i < 200; i++ {
		live, _ = tu.observe(live, 16, 13)
	}
	if tu.home != -700 {
		t.Fatalf("home moved to %+d\n%v", tu.home, tu.history)
	}
	if tu.searchAfter != tuneGarbledMax {
		t.Fatalf("search did not back off: after %d", tu.searchAfter)
	}
}

// Offsets where nothing is heard are skipped after the dwell time; the
// operator's search ends at the first clean call.
func TestTunerManualSearchTimeout(t *testing.T) {
	tu := newTuner(-700)
	live := tu.manualSearch()
	now := time.Unix(1000, 0)
	for i := 0; i < 5; i++ { // silence at the first five offsets
		tu.cur, tu.moved = live, now
		next, _, ok := tu.searchTimeout(now.Add(tuneSearchDwell))
		if !ok {
			t.Fatalf("step %d: no timeout", i)
		}
		live = next
		now = now.Add(tuneSearchDwell)
	}
	tu.cur = live
	if n, changed := tu.observe(live, 1.2, 30); !changed || n != live || tu.home != live || tu.state != "measure" {
		t.Fatalf("clean call at %+d: next %+d changed %v home %+d state %s", live, n, changed, tu.home, tu.state)
	}
	if live != -700-1200 { // +400 -400 +800 -800 +1200 -1200
		t.Fatalf("search order: at %+d", live)
	}
}
