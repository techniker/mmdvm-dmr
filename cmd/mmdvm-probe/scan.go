package main

import (
	"fmt"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

// scan cycles colour codes (and optionally frequencies) and prints what is heard.
func scan(m *mmdvm.Modem, base mmdvm.Config, freqs []uint32, dwell time.Duration, total time.Duration) {
	type key struct {
		cc uint8
		f  uint32
	}
	end := time.Now().Add(total)
	var emb dmr.EmbeddedDecoder
	var ta dmr.TalkerAlias
	for time.Now().Before(end) {
		for _, f := range freqs {
			for cc := uint8(0); cc < 16 && time.Now().Before(end); cc++ {
				cfg := base
				cfg.RXFreq, cfg.TXFreq, cfg.ColorCode = f, f, cc
				if err := m.Reconfigure(cfg); err != nil {
					fmt.Println("reconfigure:", err)
				}
				until := time.Now().Add(dwell)
				heard := false
				for time.Now().Before(until) {
					select {
					case fr := <-m.RX():
						if fr.Lost {
							continue
						}
						if !heard {
							heard = true
							until = time.Now().Add(4 * time.Second) // stay while traffic continues
						} else {
							until = time.Now().Add(1500 * time.Millisecond)
						}
						report(fr, cc, f, &emb, &ta)
					case <-time.After(50 * time.Millisecond):
					}
				}
			}
		}
	}
}

func report(fr mmdvm.Frame, cc uint8, f uint32, emb *dmr.EmbeddedDecoder, ta *dmr.TalkerAlias) {
	pfx := fmt.Sprintf("%.4f MHz CC%-2d TS%d", float64(f)/1e6, cc, fr.Slot)
	switch {
	case fr.Control&mmdvm.SyncData != 0:
		dt := dmr.DataType(fr.Control & 0x0F)
		rcc, _, _ := dmr.DecodeSlotType(fr.Burst[:])
		switch dt {
		case dmr.DTVoiceLCHeader, dmr.DTTerminatorLC:
			if lc, ok := dmr.DecodeFullLC(fr.Burst[:], dt); ok {
				kind := "TG"
				if lc.FLCO == dmr.FLCOPrivate {
					kind = "private to"
				}
				what := "voice header"
				if dt == dmr.DTTerminatorLC {
					what = "end of call"
				}
				fmt.Printf("%s  %s: source ID %d -> %s %d  (slot-type CC %d, emergency %v)\n", pfx, what, lc.Src, kind, lc.Dst, rcc, lc.Emergency())
			}
		case dmr.DTCSBK:
			if c, ok := dmr.DecodeCSBK(fr.Burst[:]); ok {
				fmt.Printf("%s  CSBK opcode 0x%02X FID 0x%02X src %d dst %d\n", pfx, c.Opcode, c.FID, c.Src(), c.Dst())
			}
		case dmr.DTDataHeader:
			if h, ok := dmr.DecodeDataHeader(fr.Burst[:]); ok {
				fmt.Printf("%s  data header: src %d -> dst %d group=%v blocks=%d\n", pfx, h.Src, h.Dst, h.Group, h.BlocksToFollow)
			}
		default:
			fmt.Printf("%s  data burst type %d\n", pfx, dt)
		}
	case fr.Control&mmdvm.SyncAudio != 0:
		emb.Reset()
	default:
		seq := fr.Control & 0x0F
		if seq >= 1 && seq <= 4 {
			if e, ok := dmr.DecodeEMB(fr.Burst[:]); ok {
				if raw, done := emb.Add(e.LCSS, dmr.GetEmbedded(fr.Burst[:])); done {
					lc := dmr.ParseLC(raw)
					switch lc.FLCO {
					case dmr.FLCOGroup, dmr.FLCOPrivate:
						fmt.Printf("%s  in-call LC: source ID %d -> %d (EMB CC %d)\n", pfx, lc.Src, lc.Dst, e.CC)
					default:
						if a, ok := ta.Add(raw); ok && a != "" {
							fmt.Printf("%s  talker alias: %q\n", pfx, a)
						}
					}
				}
			}
		}
	}
}

func watchCD(m *mmdvm.Modem) {
	last := false
	for {
		st := m.Status()
		if st.CD != last {
			fmt.Printf("%s carrier detect: %v\n", time.Now().Format("15:04:05"), st.CD)
			last = st.CD
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// sweepFreqs keeps the colour code and steps the RX frequency.
func sweepFreqs(m *mmdvm.Modem, base mmdvm.Config, freqs []uint32, dwell, total time.Duration) {
	end := time.Now().Add(total)
	var emb dmr.EmbeddedDecoder
	var ta dmr.TalkerAlias
	for time.Now().Before(end) {
		for _, f := range freqs {
			cfg := base
			cfg.RXFreq, cfg.TXFreq = f, f
			if err := m.Reconfigure(cfg); err != nil {
				fmt.Println("reconfigure:", err)
			}
			until := time.Now().Add(dwell)
			for time.Now().Before(until) {
				select {
				case fr := <-m.RX():
					if !fr.Lost {
						report(fr, cfg.ColorCode, f, &emb, &ta)
					}
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}
}
