package edge

import (
	"testing"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/engine"
)

func TestFixSync(t *testing.T) {
	cases := []struct {
		dt             dmr.DataType
		duplex, direct bool
		slot           uint8
		want           dmr.Sync
	}{
		{dmr.DTVoiceSync, false, false, 2, dmr.SyncMSVoice},
		{dmr.DTVoiceLCHeader, false, false, 2, dmr.SyncMSData},
		{dmr.DTVoiceSync, false, true, 2, dmr.SyncTDMA2Voice},
		{dmr.DTVoiceLCHeader, false, true, 2, dmr.SyncTDMA2Data},
		{dmr.DTTerminatorLC, false, true, 1, dmr.SyncTDMA1Data},
		{dmr.DTVoiceSync, true, false, 1, dmr.SyncBSVoice},
	}
	for _, c := range cases {
		b := engine.Burst{DT: c.dt}
		fixSync(&b, c.duplex, c.direct, c.slot)
		if got := dmr.DetectSync(b.Data[:]); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
		if d, ok := isDirectSync(b.Data[:]); !ok || d != (c.direct && !c.duplex) {
			t.Errorf("%+v: isDirectSync %v %v", c, d, ok)
		}
	}
}
