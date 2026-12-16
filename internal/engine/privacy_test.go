package engine

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/dmr"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

// bpCall sends a group call encrypted with Basic Privacy key n from RF.
func bpCall(e *Engine, n uint8) {
	tx := dmr.NewVoiceTx(dmr.LC{FLCO: dmr.FLCOGroup, Src: 2620001, Dst: 262}, 1, true)
	tx.SetBasicPrivacy(n)
	now := time.Now()
	for _, h := range tx.Header() {
		b := Burst{Channel: "rf:2", DT: dmr.DTVoiceLCHeader, StreamID: 5, Origin: "rf", At: now}
		copy(b.Data[:], h)
		e.Observe(b)
	}
	sil := vocoder.Silence()
	for i := 0; i < 12; i++ {
		b := Burst{Channel: "rf:2", StreamID: 5, Origin: "rf", At: now.Add(time.Duration(i) * 60 * time.Millisecond)}
		copy(b.Data[:], tx.Next([3][9]byte{sil, sil, sil}))
		b.VSeq, b.DT = tx.Seq(), dmr.DTVoice
		if tx.Seq() == 0 {
			b.DT = dmr.DTVoiceSync
		}
		e.Observe(b)
	}
	b := Burst{Channel: "rf:2", DT: dmr.DTTerminatorLC, StreamID: 5, Origin: "rf", At: now.Add(time.Second)}
	copy(b.Data[:], tx.Terminator())
	e.Observe(b)
}

func recordedFrames(t *testing.T, r *rig, path string) [][9]byte {
	f, err := os.Open(filepath.Join(r.st.RecordingsDir(), path))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rd := bufio.NewReader(f)
	io.ReadFull(rd, make([]byte, len(recMagic)))
	var out [][9]byte
	rec := make([]byte, 31)
	for {
		if _, err := io.ReadFull(rd, rec); err != nil {
			return out
		}
		for i := 0; i < 3; i++ {
			var fr [9]byte
			copy(fr[:], rec[4+9*i:])
			out = append(out, fr)
		}
	}
}

func TestBasicPrivacyReceive(t *testing.T) {
	sil := vocoder.Silence()
	for _, key := range []uint8{132, 0} {
		r := newRig(t, 9990)
		r.e.cfg.BasicPrivacyKey = key
		bpCall(r.e, 132)
		calls, _ := r.st.Calls(store.CallQuery{})
		if len(calls) != 1 {
			t.Fatalf("key %d: calls %d", key, len(calls))
		}
		c := calls[0]
		frames := recordedFrames(t, r, c.AudioPath)
		if len(frames) != 36 {
			t.Fatalf("key %d: %d frames recorded", key, len(frames))
		}
		want := "basic privacy"
		if key == 0 {
			want = "basic privacy (no key)"
		}
		if len(c.Tags) != 1 || c.Tags[0] != want {
			t.Fatalf("key %d: tags %v", key, c.Tags)
		}
		if clear := frames[0] == sil; clear != (key == 132) {
			t.Fatalf("key %d: recording decrypted=%v", key, clear)
		}
	}
}

// A Privacy Indicator header after the voice header means Enhanced Privacy
// or AES: not Basic Privacy, even with the Motorola FID and a key set.
func TestEnhancedPrivacyNotBasic(t *testing.T) {
	r := newRig(t, 9990)
	r.e.cfg.BasicPrivacyKey = 132
	lc := dmr.LC{FLCO: dmr.FLCOGroup, Src: 234219, Dst: 23425, FID: dmr.FIDMotorola, Options: dmr.OptPrivacy}
	tx := dmr.NewVoiceTx(lc, 1, true)
	now := time.Now()
	for _, h := range tx.Header() {
		b := Burst{Channel: "rf:2", DT: dmr.DTVoiceLCHeader, StreamID: 6, Origin: "rf", At: now}
		copy(b.Data[:], h)
		r.e.Observe(b)
	}
	// PI header as received from a radio (ARC4, key ID 3, MI, group 23425).
	pi := [10]byte{0x21, 0x10, 0x03, 0x73, 0x09, 0xb2, 0xfc, 0x00, 0x5b, 0x81}
	b := Burst{Channel: "rf:2", DT: dmr.DTPIHeader, StreamID: 6, Origin: "rf", At: now}
	dmr.EncodeBPTCCRC(pi, dmr.MaskPIHeader, b.Data[:])
	r.e.Observe(b)
	sil := vocoder.Silence()
	for i := 0; i < 6; i++ {
		v := Burst{Channel: "rf:2", StreamID: 6, Origin: "rf", At: now.Add(time.Duration(i) * 60 * time.Millisecond)}
		copy(v.Data[:], tx.Next([3][9]byte{sil, sil, sil}))
		v.VSeq, v.DT = tx.Seq(), dmr.DTVoice
		if tx.Seq() == 0 {
			v.DT = dmr.DTVoiceSync
		}
		r.e.Observe(v)
	}
	r.e.mu.Lock()
	ac := r.e.chans["rf:2"].call
	tags, bp, muted := append([]string{}, ac.rec.Tags...), ac.bp, ac.muted
	r.e.mu.Unlock()
	if bp != 0 || !muted || len(tags) != 1 || tags[0] != "encrypted: Enhanced Privacy (ARC4), key ID 3 (no key)" {
		t.Fatalf("bp %d muted %v tags %v", bp, muted, tags)
	}
}

// An Enhanced Privacy (ARC4) call is decrypted with the configured key over
// several superframes (the MI advances after every burst F).
func TestEnhancedPrivacyReceive(t *testing.T) {
	r := newRig(t, 9990)
	key := [5]byte{0x01, 0x23, 0x45, 0x67, 0x89}
	r.e.cfg.PrivacyKeys = map[uint8][5]byte{3: key}
	tx := dmr.NewVoiceTx(dmr.LC{FLCO: dmr.FLCOGroup, Src: 234219, Dst: 23425}, 1, true)
	tx.SetEnhancedPrivacy(3, key, 0x7309b2fc)
	now := time.Now()
	send := func(data []byte, dt dmr.DataType, seq uint8, at time.Time) {
		b := Burst{Channel: "rf:2", DT: dt, VSeq: seq, StreamID: 8, Origin: "rf", At: at}
		copy(b.Data[:], data)
		r.e.Observe(b)
	}
	for _, h := range tx.Header() {
		send(h, dmr.DTVoiceLCHeader, 0, now)
	}
	send(tx.PIHeader(), dmr.DTPIHeader, 0, now)
	sil := vocoder.Silence()
	for i := 0; i < 18; i++ {
		data := tx.Next([3][9]byte{sil, sil, sil})
		dt := dmr.DTVoice
		if tx.Seq() == 0 {
			dt = dmr.DTVoiceSync
		}
		send(data, dt, tx.Seq(), now.Add(time.Duration(i)*60*time.Millisecond))
	}
	send(tx.Terminator(), dmr.DTTerminatorLC, 0, now.Add(2*time.Second))
	calls, _ := r.st.Calls(store.CallQuery{})
	if len(calls) != 1 || len(calls[0].Tags) != 1 || calls[0].Tags[0] != "Enhanced Privacy, key ID 3" {
		t.Fatalf("calls %+v", calls)
	}
	for i, f := range recordedFrames(t, r, calls[0].AudioPath) {
		if f != sil {
			t.Fatalf("frame %d not decrypted", i)
		}
	}
}
