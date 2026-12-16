package announce

import (
	"testing"
	"time"
)

func TestEventDue(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04:05", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name string
		ev   Event
		now  string
		ok   bool
		slot string
	}{
		{"daily on time", Event{Repeat: "daily", Time: "08:30"}, "2026-12-09 08:30:05", true, "2026-12-09 08:30:00"},
		{"daily late within grace", Event{Repeat: "daily", Time: "08:30"}, "2026-12-09 08:34:00", true, "2026-12-09 08:30:00"},
		{"daily too late", Event{Repeat: "daily", Time: "08:30"}, "2026-12-09 08:40:00", false, ""},
		{"daily before time", Event{Repeat: "daily", Time: "08:30"}, "2026-12-09 08:29:00", false, ""},
		{"weekday match (Wed)", Event{Repeat: "daily", Time: "08:30", Days: []int{3}}, "2026-12-09 08:30:10", true, "2026-12-09 08:30:00"},
		{"weekday mismatch", Event{Repeat: "daily", Time: "08:30", Days: []int{1, 2}}, "2026-12-09 08:30:10", false, ""},
		{"after midnight", Event{Repeat: "daily", Time: "23:58"}, "2026-12-10 00:01:00", true, "2026-12-09 23:58:00"},
		{"once", Event{Repeat: "once", At: "2026-12-09T18:00"}, "2026-12-09 18:00:20", true, "2026-12-09 18:00:00"},
		{"once past", Event{Repeat: "once", At: "2026-12-08T18:00"}, "2026-12-09 18:00:20", false, ""},
		{"interval", Event{Repeat: "interval", IntervalMin: 30}, "2026-12-09 10:31:00", true, "2026-12-09 10:30:00"},
	}
	for _, c := range cases {
		slot, ok := c.ev.due(at(c.now))
		if ok != c.ok || (ok && !slot.Equal(at(c.slot))) {
			t.Errorf("%s: got %v %v, want %v %s", c.name, slot, ok, c.ok, c.slot)
		}
	}
}
