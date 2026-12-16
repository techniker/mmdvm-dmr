package engine

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
)

// confirmedText builds the bursts of a confirmed rate 3/4 TMS text from a
// radio to the dispatcher, as MOTOTRBO radios send it.
func confirmedText(t *testing.T, src, dst uint32, text string, seq uint8) []Burst {
	t.Helper()
	ip := dmrdata.BuildIPv4UDP(dmrdata.UDP{SrcIP: dmrdata.RadioIP(src, 12), DstIP: dmrdata.RadioIP(dst, 13),
		SrcPort: portTMS, DstPort: portTMS, Payload: dmrdata.BuildTMSText(text, 1, true)})
	pad, blocks := dmrdata.Segment(ip, dmrdata.Rate34, true)
	h := dmrdata.HeaderInfo{DPF: dmrdata.DPFConfirmed, SAP: dmrdata.SAPIP, Src: src, Dst: dst, ResponseRequested: true,
		BlocksToFollow: uint8(len(blocks)), PadOctets: pad, FullMessage: true, SendSeq: seq}
	at := time.Now()
	mk := func(dt dmr.DataType) Burst {
		at = at.Add(60 * time.Millisecond)
		return Burst{Channel: "rf:2", DT: dt, StreamID: 99, Origin: "rf", At: at}
	}
	hb := mk(dmr.DTDataHeader)
	dmr.EncodeDataHeader(dataHeader(h), hb.Data[:])
	out := []Burst{hb}
	for _, blk := range blocks {
		b := mk(dmr.DTRate34)
		var p [18]byte
		copy(p[:], blk)
		dmr.EncodeRate34(p, b.Data[:])
		out = append(out, b)
	}
	return out
}

// corrupt damages a data block beyond repair.
func corrupt(b Burst) Burst {
	for i := 0; i < 33; i++ {
		if i < 13 || i > 19 { // keep the sync field
			b.Data[i] ^= 0x5A
		}
	}
	return b
}

func lastText(r *rig, peer uint32) string {
	ms, _ := r.st.Messages(peer, nil, 5)
	for _, m := range ms {
		if m.Direction == "in" {
			return m.Text
		}
	}
	return ""
}

func responses(r *rig) int {
	n := 0
	for _, b := range r.take() {
		if b.DT != dmr.DTDataHeader {
			continue
		}
		if h, ok := dmr.DecodeDataHeader(b.Data[:]); ok && h.DPF == dmrdata.DPFResponse {
			n++
		}
	}
	return n
}

func TestDamagedConfirmedDataCombinesAttempts(t *testing.T) {
	r := newRig(t, 2360)
	bursts := confirmedText(t, 234219, 2360, "Bitte Rückruf, Tor 4 ist blockiert", 3)
	if len(bursts) < 4 {
		t.Fatalf("want several blocks, got %d bursts", len(bursts))
	}

	// Attempt 1: block 1 is lost. No response, nothing delivered.
	for i, b := range bursts {
		if i == 2 {
			b = corrupt(b)
		}
		r.e.Observe(b)
	}
	if n := responses(r); n != 0 {
		t.Fatalf("damaged packet answered %d times", n)
	}

	// Attempt 2 (the radio's retry): block 2 is lost instead. Together the
	// attempts hold every block: answer and deliver.
	for i, b := range bursts {
		if i == 3 {
			b = corrupt(b)
		}
		r.e.Observe(b)
	}
	if n := responses(r); n != 1 {
		t.Fatalf("combined packet answered %d times, want 1", n)
	}
	got := lastText(r, 234219)
	if got != "Bitte Rückruf, Tor 4 ist blockiert" {
		t.Fatalf("message %q", got)
	}
}

func TestMissingBurstCompletedFromEarlierAttempt(t *testing.T) {
	r := newRig(t, 2360)
	bursts := confirmedText(t, 234219, 2360, "Lage ruhig, Streife 2 auf dem Rückweg", 5)
	// Attempt 1: complete except the last block is damaged.
	for i, b := range bursts {
		if i == len(bursts)-1 {
			b = corrupt(b)
		}
		r.e.Observe(b)
	}
	// Attempt 2: the last block is not received at all.
	for _, b := range bursts[:len(bursts)-1] {
		r.e.Observe(b)
	}
	// No attempt so far holds the last block intact: nothing is answered.
	time.Sleep(400 * time.Millisecond)
	if n := responses(r); n != 0 {
		t.Fatalf("incomplete packet answered")
	}
	// Attempt 3: block 1 goes missing, but the earlier attempts held it
	// intact. The packet is completed once the radio stops sending.
	for i, b := range bursts {
		if i == 2 {
			continue
		}
		r.e.Observe(b)
	}
	waitFor(t, "response", func() bool { return responses(r) == 1 })
	got := lastText(r, 234219)
	if got != "Lage ruhig, Streife 2 auf dem Rückweg" {
		t.Fatalf("message %q", got)
	}
}

// Every block of every attempt carries bit errors, more than the trellis
// code corrects; the repeats together still give the message.
func TestBitLevelCombiningAcrossRepeats(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	delivered := 0
	const runs = 20
	for run := 0; run < runs; run++ {
		r := newRig(t, 2360)
		text := fmt.Sprintf("Lagemeldung %d: alles ruhig", run)
		bursts := confirmedText(t, 234219, 2360, text, uint8(run%8))
		for attempt := 0; attempt < 3 && lastText(r, 234219) == ""; attempt++ {
			for i, b := range bursts {
				if i > 0 {
					for _, k := range rng.Perm(dmr.InfoBits)[:6] {
						pos := dmr.InfoBitPos(k)
						b.Data[pos>>3] ^= 1 << (7 - uint(pos&7))
					}
				}
				r.e.Observe(b)
			}
		}
		if lastText(r, 234219) == text {
			delivered++
		} else if got := lastText(r, 234219); got != "" {
			t.Fatalf("wrong text delivered: %q", got)
		}
	}
	t.Logf("delivered %d/%d with 6 bit errors per block in every attempt", delivered, runs)
	if delivered < runs*3/4 {
		t.Fatalf("only %d/%d delivered", delivered, runs)
	}
}
