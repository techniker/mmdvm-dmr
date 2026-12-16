package edge

import (
	"fmt"
	"sort"
	"time"
)

// tuner finds the RX frequency offset with the lowest bit error rate, from
// the BER of received voice calls. It is a slow hill climb that never needs
// test transmissions:
//
//  1. measure: collect a few calls at the current offset (home)
//  2. probe: move one step to a neighbour, collect a few calls there; if the
//     neighbour is clearly better it becomes home and the climb continues
//     in that direction, else the other side is tried
//  3. when neither side is better the step is halved (200 → 100 → 50 Hz);
//     at the smallest step the tuner settles
//  4. settled: after a number of calls it checks the neighbours again, so
//     drift (temperature, ageing) is followed
//
// Probes stay within one step of the best offset, so calls during a probe
// are at most slightly worse than at home.
//
// The climb needs calls that decode. A radio whose own frequency error is
// far from the one the offset was set for (a different model, a cold
// radio) arrives garbled at every nearby offset: the BER is flat at its
// ceiling and the calls are cut short. Then a coarse search takes over:
//
//  5. search: after a few garbled calls in a row (or when the operator asks)
//     the tuner steps outwards from home in tuneSearchStep steps up to
//     tuneSearchSpan, one call (or tuneSearchDwell of silence) per offset.
//     The first offset at which a call decodes cleanly becomes home and the
//     fine climb starts from there; if none does, the lowest-BER offset wins
//     when it is clearly better, else home stays. Fruitless searches back off.
type tuner struct {
	start, home, cur int // offsets in Hz: where tuning began, best so far, live now
	dir, step        int
	triedOther       bool
	state            string // measure | probe | settled | search
	samples          map[int][]tuneSample
	settledCalls     int
	history          []string

	garbled     int   // garbled calls in a row
	searchAfter int   // garbled calls that start a search (backs off)
	search      []int // offsets of the running search
	searchIdx   int
	searchBER   map[int]float64 // best call BER per searched offset
	moved       time.Time       // when the hat was last retuned to cur
}

type tuneSample struct {
	ber    float64 // percent
	frames int
}

const (
	tuneStartStep  = 200
	tuneMinStep    = 50
	tuneMaxDev     = 2000 // Hz from the starting offset
	tuneMinCalls   = 3
	tuneMinFrames  = 50 // 3 s of voice
	tuneKeep       = 12 // samples kept per offset
	tuneRecheck    = 40 // calls between checks once settled
	tuneBetterRel  = 0.85
	tuneBetterAbs  = 0.05 // percentage points
	tuneMinCallLen = 10   // frames (0.6 s); shorter calls say little

	tuneLostBER     = 8.0 // % : a call this bad did not really decode
	tuneGoodBER     = 4.0 // % : a call this good decoded cleanly
	tuneGarbled     = 2   // garbled calls in a row that start a search
	tuneGarbledMax  = 32  // back-off limit
	tuneSearchStep  = 400
	tuneSearchSpan  = 3200 // Hz either side of home
	tuneSearchDwell = 6 * time.Second
	tuneSearchMin   = 3 // frames: even a fragment shows whether sync held
)

func newTuner(offset int) *tuner {
	return &tuner{start: offset, home: offset, cur: offset, dir: 1, step: tuneStartStep, state: "measure",
		samples: map[int][]tuneSample{}, searchAfter: tuneGarbled}
}

func (t *tuner) add(off int, s tuneSample) {
	l := append(t.samples[off], s)
	if len(l) > tuneKeep {
		l = l[len(l)-tuneKeep:]
	}
	t.samples[off] = l
}

// mean returns the frame-weighted BER at an offset and whether there are
// enough samples to judge it.
func (t *tuner) mean(off int) (float64, bool) {
	var w, sum float64
	calls, frames := 0, 0
	for _, s := range t.samples[off] {
		w += float64(s.frames)
		sum += s.ber * float64(s.frames)
		calls++
		frames += s.frames
	}
	if w == 0 {
		return 0, false
	}
	return sum / w, calls >= tuneMinCalls && frames >= tuneMinFrames
}

func (t *tuner) note(format string, a ...any) {
	t.history = append(t.history, fmt.Sprintf(format, a...))
	if len(t.history) > 20 {
		t.history = t.history[len(t.history)-20:]
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// probeFrom starts a probe one step from home in the current direction, or
// returns false when that leaves the allowed range.
func (t *tuner) probeFrom() (int, bool) {
	next := t.home + t.dir*t.step
	if abs(next-t.start) > tuneMaxDev {
		return 0, false
	}
	delete(t.samples, next) // judge the neighbour on fresh calls only
	t.state = "probe"
	return next, true
}

// observe records a received call made at the live offset cur and returns
// the offset to use next and whether the best offset (home) changed.
func (t *tuner) observe(cur int, ber float64, frames int) (next int, homeChanged bool) {
	if t.state == "search" {
		if frames < tuneSearchMin {
			return cur, false
		}
		t.cur = cur
		return t.searchCall(cur, ber)
	}
	if frames < tuneMinCallLen {
		return cur, false
	}
	t.cur = cur
	if ber >= tuneLostBER {
		t.garbled++
		if t.garbled >= t.searchAfter {
			t.note("%d garbled calls in a row (BER %.1f %%): searching wider", t.garbled, ber)
			return t.startSearch(), false
		}
		return cur, false // a garbled call says nothing about small steps
	}
	t.garbled = 0
	t.searchAfter = tuneGarbled
	t.add(cur, tuneSample{ber: ber, frames: frames})
	switch t.state {
	case "measure":
		if cur != t.home {
			return t.home, false
		}
		if _, ok := t.mean(t.home); !ok {
			return cur, false
		}
		return t.nextProbe()

	case "probe":
		if cur == t.home {
			return t.nextProbe()
		}
		mp, ok := t.mean(cur)
		if !ok {
			return cur, false
		}
		mh, _ := t.mean(t.home)
		if mp < mh*tuneBetterRel && mh-mp >= tuneBetterAbs {
			t.note("%+d Hz better than %+d Hz (BER %.2f %% vs %.2f %%)", cur, t.home, mp, mh)
			t.home = cur
			t.triedOther = false
			if n, ok := t.probeFrom(); ok {
				return n, true
			}
			t.settle()
			return t.home, true
		}
		t.note("%+d Hz not better than %+d Hz (BER %.2f %% vs %.2f %%)", cur, t.home, mp, mh)
		if !t.triedOther {
			t.triedOther = true
			t.dir = -t.dir
			if n, ok := t.probeFrom(); ok {
				return n, false
			}
		}
		if t.step > tuneMinStep {
			t.step /= 2
			t.triedOther = false
			return t.nextProbe()
		}
		t.settle()
		return t.home, false

	case "settled":
		if cur != t.home {
			return t.home, false
		}
		t.settledCalls++
		if t.settledCalls >= tuneRecheck {
			t.step = tuneMinStep
			t.triedOther = false
			t.note("re-checking neighbours of %+d Hz", t.home)
			return t.nextProbe()
		}
	}
	return t.home, false
}

func (t *tuner) nextProbe() (int, bool) {
	if n, ok := t.probeFrom(); ok {
		return n, false
	}
	t.dir = -t.dir
	if n, ok := t.probeFrom(); ok {
		return n, false
	}
	t.settle()
	return t.home, false
}

// startSearch begins a coarse search around home and returns its first offset.
func (t *tuner) startSearch() int {
	t.search = t.search[:0]
	for d := tuneSearchStep; d <= tuneSearchSpan; d += tuneSearchStep {
		t.search = append(t.search, t.home+d, t.home-d)
	}
	t.searchIdx = 0
	t.searchBER = map[int]float64{}
	t.state = "search"
	t.garbled = 0
	return t.search[0]
}

// searchCall judges a call received during a search.
func (t *tuner) searchCall(cur int, ber float64) (int, bool) {
	if b, ok := t.searchBER[cur]; !ok || ber < b {
		t.searchBER[cur] = ber
	}
	if ber < tuneGoodBER && cur != t.home {
		t.note("search: clean call at %+d Hz (BER %.2f %%)", cur, ber)
		t.adopt(cur)
		return cur, true
	}
	if ber < tuneGoodBER { // home decodes again after all
		t.endSearch()
		return t.home, false
	}
	if cur != t.search[t.searchIdx] { // heard before the hat moved there
		return t.search[t.searchIdx], false
	}
	return t.searchNext()
}

// searchNext moves on to the next offset, or ends the search.
func (t *tuner) searchNext() (int, bool) {
	t.searchIdx++
	if t.searchIdx < len(t.search) {
		return t.search[t.searchIdx], false
	}
	best, bestBER := t.home, 0.0
	for off, b := range t.searchBER {
		if off != t.home && (best == t.home || b < bestBER) {
			best, bestBER = off, b
		}
	}
	homeBER, haveHome := t.searchBER[t.home]
	if best != t.home && bestBER < tuneLostBER && (!haveHome || bestBER < homeBER*0.7) {
		t.note("search: best was %+d Hz (BER %.2f %%)", best, bestBER)
		t.adopt(best)
		return best, true
	}
	t.note("search: no offset within %d Hz decoded better; staying at %+d Hz", tuneSearchSpan, t.home)
	t.searchAfter = min(t.searchAfter*2, tuneGarbledMax)
	t.endSearch()
	return t.home, false
}

// searchTimeout moves on when nothing was received at a search offset for a
// while (sync never held there). ok=false when there is nothing to do.
func (t *tuner) searchTimeout(now time.Time) (int, bool, bool) {
	if t.state != "search" || t.moved.IsZero() || t.cur != t.search[t.searchIdx] || now.Sub(t.moved) < tuneSearchDwell {
		return 0, false, false
	}
	next, changed := t.searchNext()
	return next, changed, true
}

func (t *tuner) adopt(off int) {
	t.home, t.start, t.step, t.dir, t.triedOther = off, off, tuneStartStep, 1, false
	t.samples = map[int][]tuneSample{}
	t.endSearch()
}

func (t *tuner) endSearch() {
	t.state = "measure"
	t.search = nil
	t.garbled = 0
	t.moved = time.Time{}
}

// manualSearch starts a search at once (operator request).
func (t *tuner) manualSearch() int {
	t.note("search started by operator")
	t.searchAfter = tuneGarbled
	return t.startSearch()
}

func (t *tuner) settle() {
	t.state = "settled"
	t.settledCalls = 0
	m, _ := t.mean(t.home)
	t.note("settled at %+d Hz (BER %.2f %%)", t.home, m)
}

// TuneStatus is the tuner state for the web UI.
type TuneStatus struct {
	Enabled  bool         `json:"enabled"`
	FollowTX bool         `json:"followTx"`
	State    string       `json:"state"`
	Best     int          `json:"bestOffset"`
	Live     int          `json:"liveOffset"`
	Step     int          `json:"step"`
	Offsets  []TuneOffset `json:"offsets"`
	History  []string     `json:"history"`
	Error    string       `json:"error,omitempty"`
	Pending  *int         `json:"pending,omitempty"`
	// Search progress: offsets tried so far of the total.
	SearchDone  int `json:"searchDone,omitempty"`
	SearchTotal int `json:"searchTotal,omitempty"`
}

type TuneOffset struct {
	Offset int     `json:"offset"`
	BER    float64 `json:"ber"`
	Calls  int     `json:"calls"`
	Frames int     `json:"frames"`
}

func (t *tuner) status() TuneStatus {
	s := TuneStatus{State: t.state, Best: t.home, Live: t.cur, Step: t.step, History: append([]string{}, t.history...)}
	if t.state == "search" {
		s.SearchDone, s.SearchTotal = t.searchIdx, len(t.search)
	}
	for off, l := range t.samples {
		if len(l) == 0 {
			continue
		}
		m, _ := t.mean(off)
		o := TuneOffset{Offset: off, BER: m, Calls: len(l)}
		for _, x := range l {
			o.Frames += x.frames
		}
		s.Offsets = append(s.Offsets, o)
	}
	sort.Slice(s.Offsets, func(i, j int) bool { return s.Offsets[i].Offset < s.Offsets[j].Offset })
	return s
}
