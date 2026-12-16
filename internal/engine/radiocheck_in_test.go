package engine

import (
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
)

// A radio checking the dispatcher ID gets the answer a radio would give.
func TestRadioCheckFromRadioIsAnswered(t *testing.T) {
	r := newRig(t, 2360)
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = csbkRadioCheck
	cs.FID = fidMotorola
	put24(cs.Data[2:], 234219) // checker
	put24(cs.Data[5:], 2360)   // checked: the dispatcher
	b := Burst{Channel: "rf:2", DT: dmr.DTCSBK, StreamID: 5, Origin: "rf", At: time.Now()}
	dmr.EncodeCSBK(cs, b.Data[:])
	r.e.Observe(b)

	out := r.take()
	if len(out) != 1 || out[0].DT != dmr.DTCSBK {
		t.Fatalf("want one CSBK answer, got %d bursts", len(out))
	}
	ans, ok := dmr.DecodeCSBK(out[0].Data[:])
	if !ok || ans.Opcode != csbkRadioCheck || ans.FID != fidMotorola || ans.Data[1] != 0x80 ||
		ans.Dst() != 234219 || ans.Src() != 2360 {
		t.Fatalf("answer %+v", ans)
	}

	// A check for another radio is not answered.
	put24(cs.Data[5:], 234220)
	dmr.EncodeCSBK(cs, b.Data[:])
	r.e.Observe(b)
	if n := len(r.take()); n != 0 {
		t.Fatalf("answered a check for another radio (%d bursts)", n)
	}
}
