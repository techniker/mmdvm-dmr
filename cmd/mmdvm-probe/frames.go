package main

import (
	"fmt"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

// frames prints every received burst with timing, sequence and AMBE bit errors.
func frames(m *mmdvm.Modem, total time.Duration) {
	end := time.Now().Add(total)
	var last time.Time
	var bursts, errs, bits, lost, gaps int
	for time.Now().Before(end) {
		select {
		case fr := <-m.RX():
			gap := ""
			if !last.IsZero() {
				d := fr.At.Sub(last)
				if d > 90*time.Millisecond && d < 2*time.Second {
					gap = fmt.Sprintf(" GAP %dms", d.Milliseconds())
					gaps++
				}
			}
			last = fr.At
			ts := fr.At.Format("15:04:05.000")
			if fr.Lost {
				lost++
				fmt.Printf("%s TS%d *** SYNC LOST ***%s\n", ts, fr.Slot, gap)
				continue
			}
			rssi := ""
			if fr.HasRSSI {
				rssi = fmt.Sprintf(" rssi=%d", fr.RSSIRaw)
			}
			switch {
			case fr.Control&mmdvm.SyncData != 0:
				fmt.Printf("%s TS%d data type %d%s%s\n", ts, fr.Slot, fr.Control&0x0F, rssi, gap)
			default:
				seq := fr.Control & 0x0F
				if fr.Control&mmdvm.SyncAudio != 0 {
					seq = 0
				}
				e := 0
				for _, a := range dmr.ExtractAMBE(fr.Burst[:]) {
					e += dmr.AMBEErrors(a)
				}
				bursts++
				errs += e
				bits += 141
				fmt.Printf("%s TS%d voice %c errs=%2d/141%s%s\n", ts, fr.Slot, "ABCDEF"[seq%6], e, rssi, gap)
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	if bits > 0 {
		fmt.Printf("SUMMARY voice bursts=%d BER=%.2f%% sync-lost=%d gaps=%d\n", bursts, float64(errs)*100/float64(bits), lost, gaps)
	}
}

// berSweep steps the RX offset and measures voice BER at each step.
func berSweep(m *mmdvm.Modem, base mmdvm.Config, f0 uint32, from, to, step int, dwell time.Duration) {
	type res struct {
		off          int
		bursts, errs int
	}
	var results []res
	for off := from; off <= to; off += step {
		cfg := base
		cfg.RXFreq = uint32(int(f0) + off)
		if err := m.Reconfigure(cfg); err != nil {
			fmt.Println("reconfigure:", err)
		}
		r := res{off: off}
		until := time.Now().Add(dwell)
		for time.Now().Before(until) {
			select {
			case fr := <-m.RX():
				if fr.Lost || fr.Control&mmdvm.SyncData != 0 {
					continue
				}
				for _, a := range dmr.ExtractAMBE(fr.Burst[:]) {
					r.errs += dmr.AMBEErrors(a)
				}
				r.bursts++
			case <-time.After(50 * time.Millisecond):
			}
		}
		ber := -1.0
		if r.bursts > 0 {
			ber = float64(r.errs) * 100 / float64(r.bursts*141)
		}
		fmt.Printf("offset %+5d Hz: bursts=%3d BER=%6.2f%%\n", off, r.bursts, ber)
		results = append(results, r)
	}
	best := -1
	for i, r := range results {
		if r.bursts < 10 {
			continue
		}
		if best < 0 || r.errs*results[best].bursts < results[best].errs*r.bursts {
			best = i
		}
	}
	if best >= 0 {
		r := results[best]
		fmt.Printf("BEST offset %+d Hz (BER %.2f%%)\n", r.off, float64(r.errs)*100/float64(r.bursts*141))
	}
}
