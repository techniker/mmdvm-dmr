// dmr-fakespot logs into a dmr-hub (or any Homebrew master) as a hotspot and
// generates traffic: voice calls, emergencies, ARS registrations and LRRP
// positions. For testing and demos without radio hardware.
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"os/signal"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/dmrdata"
	"sixtopia.net/mmdvm-dmr/internal/homebrew"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

func main() {
	addr := flag.String("hub", "127.0.0.1:62031", "hub Homebrew address")
	id := flag.Uint("id", 2620099, "hotspot ID")
	pass := flag.String("password", "passw0rd", "hub password")
	call := flag.String("callsign", "DL0SIM", "hotspot callsign")
	radios := flag.Int("radios", 4, "number of simulated radios")
	dispatcher := flag.Uint("dispatcher", 9990, "dispatcher ID (ARS/LRRP destination)")
	once := flag.Bool("once", false, "send one call, one registration, one position and one emergency, then exit")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	cl := homebrew.NewClient(homebrew.ClientConfig{Address: *addr, ID: uint32(*id), Password: *pass,
		Peer: homebrew.PeerConfig{Callsign: *call, RXFreq: 438800000, TXFreq: 438800000, ColorCode: 1, Slots: '4',
			Latitude: 50.11, Longitude: 8.68, Location: "Simulator", SoftwareID: "dmr-fakespot"}}, log)
	go cl.Run(ctx)
	go func() {
		for range cl.RX() {
		}
	}()
	for {
		if st, _, _ := cl.State(); st == homebrew.StateConnected {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	log.Info("connected")
	base := uint32(2620100)
	s := &sim{cl: cl, disp: uint32(*dispatcher)}
	for i := 0; i < *radios; i++ {
		s.ars(base + uint32(i))
		s.position(base+uint32(i), 50.11+rand.Float64()*0.05, 8.68+rand.Float64()*0.05)
	}
	if *once {
		s.voice(base, 262, false, 3*time.Second)
		s.emergency(base + 1)
		time.Sleep(time.Second)
		return
	}
	for ctx.Err() == nil {
		r := base + uint32(rand.Intn(*radios))
		switch rand.Intn(10) {
		case 0:
			s.position(r, 50.11+rand.Float64()*0.05, 8.68+rand.Float64()*0.05)
		case 1:
			if rand.Intn(5) == 0 {
				s.emergency(r)
			}
		default:
			s.voice(r, []uint32{262, 91, 9}[rand.Intn(3)], false, time.Duration(2+rand.Intn(6))*time.Second)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(3+rand.Intn(8)) * time.Second):
		}
	}
}

type sim struct {
	cl   *homebrew.Client
	disp uint32
}

func (s *sim) send(src, dst uint32, private bool, stream uint32, ft, dtv uint8, data []byte) {
	p := homebrew.Packet{Src: src, Dst: dst, Slot: 2, Private: private, StreamID: stream, FrameType: ft, DTypeVSeq: dtv}
	copy(p.Burst[:], data)
	_ = s.cl.Send(p)
}

func (s *sim) voice(src, dst uint32, emergency bool, d time.Duration) {
	lc := dmr.LC{FLCO: dmr.FLCOGroup, Src: src, Dst: dst}
	if emergency {
		lc.Options = 0x80
	}
	tx := dmr.NewVoiceTx(lc, 1, true)
	stream := rand.Uint32()
	for _, h := range tx.Header() {
		s.send(src, dst, false, stream, homebrew.FrameDataSync, uint8(dmr.DTVoiceLCHeader), h)
		time.Sleep(60 * time.Millisecond)
	}
	sil := vocoder.Silence()
	for t := time.Duration(0); t < d; t += 60 * time.Millisecond {
		b := tx.Next([3][9]byte{sil, sil, sil})
		ft := uint8(homebrew.FrameVoice)
		if tx.Seq() == 0 {
			ft = homebrew.FrameVoiceSync
		}
		s.send(src, dst, false, stream, ft, tx.Seq(), b)
		time.Sleep(60 * time.Millisecond)
	}
	s.send(src, dst, false, stream, homebrew.FrameDataSync, uint8(dmr.DTTerminatorLC), tx.Terminator())
	fmt.Printf("voice %d -> TG %d (%s)\n", src, dst, d)
}

func (s *sim) data(src, dst uint32, port uint16, payload []byte) {
	ip := dmrdata.BuildIPv4UDP(dmrdata.UDP{SrcIP: dmrdata.RadioIP(src, 12), DstIP: dmrdata.RadioIP(dst, 13),
		SrcPort: port, DstPort: port, Payload: payload})
	pad, blocks := dmrdata.Segment(ip, dmrdata.Rate12, false)
	stream := rand.Uint32()
	h := dmr.DataHeader{DPF: dmrdata.DPFUnconfirmed, SAP: dmrdata.SAPIP, Src: src, Dst: dst,
		BlocksToFollow: uint8(len(blocks)), PadOctets: pad, FullMessage: true}
	var b [33]byte
	dmr.EncodeDataHeader(h, b[:])
	dmr.EncodeSlotType(b[:], 1, dmr.DTDataHeader)
	dmr.SetSync(b[:], dmr.SyncMSData)
	s.send(src, dst, true, stream, homebrew.FrameDataSync, uint8(dmr.DTDataHeader), b[:])
	for _, blk := range blocks {
		var p [12]byte
		copy(p[:], blk)
		dmr.EncodeRate12(p, b[:])
		dmr.EncodeSlotType(b[:], 1, dmr.DTRate12)
		s.send(src, dst, true, stream, homebrew.FrameDataSync, uint8(dmr.DTRate12), b[:])
		time.Sleep(60 * time.Millisecond)
	}
}

func (s *sim) ars(src uint32) {
	reg, _ := hex.DecodeString("0007F0200231310000")
	s.data(src, s.disp, 4005, reg)
	fmt.Printf("ARS register %d\n", src)
}

func (s *sim) position(src uint32, lat, lon float64) {
	// Immediate location response: request id "c1", point-2d.
	doc := []byte{0x22, 0x02, 'c', '1', 0x51}
	doc = append(doc, encLat(lat)...)
	doc = append(doc, encLon(lon)...)
	s.data(src, s.disp, 4001, append([]byte{0x07, byte(len(doc))}, doc...))
	fmt.Printf("position %d %.5f %.5f\n", src, lat, lon)
}

func encLat(v float64) []byte {
	x := uint32(v / 90 * float64(uint32(1)<<31))
	return []byte{byte(x >> 24), byte(x >> 16), byte(x >> 8), byte(x)}
}

func encLon(v float64) []byte {
	x := uint32(int32(v / 180 * float64(uint32(1)<<31)))
	return []byte{byte(x >> 24), byte(x >> 16), byte(x >> 8), byte(x)}
}

func (s *sim) emergency(src uint32) {
	var cs dmr.CSBK
	cs.LB = true
	cs.Opcode = dmr.CSBKOCallEmergency
	cs.FID = 0x10
	cs.Data[2], cs.Data[3], cs.Data[4] = 0, 1, 6 // TG 262
	cs.Data[5], cs.Data[6], cs.Data[7] = byte(src>>16), byte(src>>8), byte(src)
	var b [33]byte
	dmr.EncodeCSBK(cs, b[:])
	dmr.EncodeSlotType(b[:], 1, dmr.DTCSBK)
	dmr.SetSync(b[:], dmr.SyncMSData)
	s.send(src, 262, false, rand.Uint32(), homebrew.FrameDataSync, uint8(dmr.DTCSBK), b[:])
	fmt.Printf("EMERGENCY alarm %d\n", src)
	s.voice(src, 262, true, 2*time.Second)
}
