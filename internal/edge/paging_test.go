package edge

import (
	"strings"
	"testing"
)

func TestMigratePagingMovesOldFrequency(t *testing.T) {
	c := Defaults()
	c.Paging = PagingCfg{}
	c.Modem.POCSAGFrequency = 439_987_500
	migratePaging(&c)
	if len(c.Paging.Frequencies) != 1 || c.Paging.Frequencies[0].Frequency != 439_987_500 {
		t.Fatalf("frequencies = %+v", c.Paging.Frequencies)
	}
	if c.Modem.POCSAGFrequency != 0 || c.Paging.Pagers == nil {
		t.Fatalf("not cleaned up: %+v", c)
	}
	// A configured list is never overwritten.
	c.Modem.POCSAGFrequency = 466_075_000
	migratePaging(&c)
	if len(c.Paging.Frequencies) != 1 || c.Paging.Frequencies[0].Frequency != 439_987_500 {
		t.Fatalf("list changed: %+v", c.Paging.Frequencies)
	}
}

func TestValidatePaging(t *testing.T) {
	ok := PagingCfg{
		Frequencies: []PagingFreq{{Name: "A", Frequency: 439_987_500}, {Name: "B", Frequency: 466_075_000}},
		Pagers:      []PagerEntry{{Name: "Fire", RIC: 1234567, Kind: "alpha", Function: 3, Frequency: 466_075_000}},
	}
	if e := validatePaging(ok); len(e) != 0 {
		t.Fatalf("valid config rejected: %v", e)
	}
	bad := PagingCfg{
		Frequencies: []PagingFreq{{Name: "A", Frequency: 439_987}, {Name: "B", Frequency: 466_075_000}, {Name: "C", Frequency: 466_075_000}},
		Pagers: []PagerEntry{
			{Name: "", RIC: 1, Kind: "alpha"},
			{Name: "Big", RIC: 1 << 22, Kind: "alpha"},
			{Name: "Fn", RIC: 2, Kind: "alpha", Function: 4},
			{Name: "Kind", RIC: 3, Kind: "voice"},
			{Name: "Freq", RIC: 4, Kind: "tone", Frequency: 430_000_000},
		},
	}
	got := strings.Join(validatePaging(bad), "\n")
	for _, want := range []string{"given in Hz", "listed twice", "needs a name", "RIC must be", "function must be", "type must be", "not in the paging frequency list"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestPagingFreqsFallBackToTX(t *testing.T) {
	c := Defaults()
	if f := pagingFreqs(c); len(f) != 1 || f[0].Frequency != c.Modem.TXFrequency {
		t.Fatalf("fallback = %+v", f)
	}
	if defaultPagingFreq(c) != c.Modem.TXFrequency {
		t.Fatal("default not TX")
	}
	c.Paging.Frequencies = []PagingFreq{{Name: "P", Frequency: 439_987_500}}
	if defaultPagingFreq(c) != 439_987_500 {
		t.Fatal("default not first listed")
	}
}
