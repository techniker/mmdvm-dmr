package edge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

func TestModemStatsBuckets(t *testing.T) {
	var s modemStats
	now := time.Now()
	var burst [33]byte
	dmr.SetSync(burst[:], dmr.SyncTDMA1Voice)
	s.add(mmdvm.Frame{Slot: 1, Control: mmdvm.SyncAudio, Burst: burst, RSSIRaw: 50, HasRSSI: true, At: now})
	s.add(mmdvm.Frame{Slot: 1, Control: 1, Burst: burst, RSSIRaw: 60, HasRSSI: true, At: now})
	s.add(mmdvm.Frame{Slot: 2, Control: mmdvm.SyncData | 3, Burst: burst, At: now})
	s.add(mmdvm.Frame{Slot: 2, Lost: true, At: now})

	got := s.samples(now.Unix() - 5)
	if len(got) != 2 {
		t.Fatalf("samples: %+v", got)
	}
	a, b := got[0], got[1]
	if a.Slot != 1 || a.Voice != 2 || a.RSSI == nil || *a.RSSI != -55 || *a.RSSIMin != -60 || *a.RSSIMax != -50 || a.BER == nil || a.Direct != 1 {
		t.Fatalf("slot 1: %+v", a)
	}
	if b.Slot != 2 || b.Data != 1 || b.Lost != 1 || b.RSSI != nil || b.BER != nil {
		t.Fatalf("slot 2: %+v", b)
	}
	if len(s.samples(now.Unix())) != 0 {
		t.Fatal("since excludes the current second")
	}
}

// The status page reads slots as a JSON number list.
func TestModemLiveSlotsJSON(t *testing.T) {
	b, err := json.Marshal(ModemLive{Slots: slotList(ModemCfg{Slots: "both"})})
	if err != nil || !strings.Contains(string(b), `"slots":[1,2]`) {
		t.Fatalf("%s %v", b, err)
	}
}
