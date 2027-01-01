// Package announce plays uploaded audio files and synthesised speech on air,
// and runs the periodic station identification and time announcements.
package announce

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/audio"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/sysutil"
	"sixtopia.net/mmdvm-dmr/internal/tts"
)

// Periodic is one scheduled announcement.
type Periodic struct {
	Enabled     bool   `json:"enabled"`
	IntervalMin int    `json:"intervalMin"`
	Text        string `json:"text"`
	Dst         uint32 `json:"dst"`
	Group       bool   `json:"group"`
	// OnlyAfterActivity skips the announcement when nothing was heard since
	// the previous one (station ID only).
	OnlyAfterActivity bool `json:"onlyAfterActivity,omitempty"`
}

// Event is a scheduled text-to-speech announcement.
type Event struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Text    string `json:"text"`
	Voice   string `json:"voice,omitempty"` // empty = default voice
	Dst     uint32 `json:"dst"`
	Group   bool   `json:"group"`
	// Repeat is "once" (At), "daily" (Time, on Days or every day) or
	// "interval" (every IntervalMin minutes, aligned to the clock).
	Repeat      string `json:"repeat"`
	At          string `json:"at,omitempty"`   // once: local "2006-01-02T15:04"
	Time        string `json:"time,omitempty"` // daily: local "15:04"
	Days        []int  `json:"days,omitempty"` // daily: 0 = Sunday … 6; empty = every day
	IntervalMin int    `json:"intervalMin,omitempty"`
}

// Config is the "announce" section of the node configuration.
type Config struct {
	Voice   string   `json:"voice"`   // TTS voice ID, empty = first available
	Channel string   `json:"channel"` // channel for scheduled announcements, empty = first
	ID      Periodic `json:"id"`
	Clock   Periodic `json:"clock"`
	Events  []Event  `json:"events"`
}

// Defaults returns sensible German defaults (texts can be edited in the UI).
func Defaults() Config {
	return Config{
		ID:     Periodic{IntervalMin: 15, Text: "Hier ist {callsign}.", Dst: 0, Group: true, OnlyAfterActivity: true},
		Clock:  Periodic{IntervalMin: 60, Text: "Es ist {time}. Heute ist {weekday}, der {date}.", Group: true},
		Events: []Event{},
	}
}

// File is an uploaded announcement.
type File struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	DurationMs int64     `json:"durationMs"`
	Created    time.Time `json:"created"`
}

// Service is the announcement subsystem.
type Service struct {
	e        *engine.Engine
	tts      *tts.Engine
	dir      string
	log      *slog.Logger
	cfg      func() Config
	callsign func() string

	mu        sync.Mutex
	lastID    time.Time
	lastClock time.Time
	playing   bool
	active    map[string]*Playout
	lastEvent map[string]time.Time // last scheduled slot fired per event
	started   time.Time
}

// Playout is a queued or running transmission.
type Playout struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	File       string     `json:"file,omitempty"`
	Channel    string     `json:"channel"`
	Dst        uint32     `json:"dst"`
	Group      bool       `json:"group"`
	State      string     `json:"state"` // waiting | onair
	Queued     time.Time  `json:"queued"`
	Started    *time.Time `json:"started,omitempty"`
	DurationMs int64      `json:"durationMs"`
	User       string     `json:"user"`
	cancel     context.CancelFunc
}

// New creates the service; cfg and callsign are read on every use so config
// changes apply without a restart.
func New(e *engine.Engine, t *tts.Engine, dataDir string, cfg func() Config, callsign func() string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	dir := filepath.Join(dataDir, "announcements")
	_ = os.MkdirAll(dir, 0o750)
	return &Service{e: e, tts: t, dir: dir, cfg: cfg, callsign: callsign, log: log, active: map[string]*Playout{},
		lastEvent: map[string]time.Time{}, started: time.Now()}
}

// Schedule returns the saved announcement configuration.
func (s *Service) Schedule() Config { return s.cfg() }

// Voices lists TTS voices.
func (s *Service) Voices() []tts.Voice { return s.tts.Voices() }

// Files lists uploaded files, newest first.
func (s *Service) Files() []File {
	metas, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	out := []File{}
	for _, m := range metas {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		var f File
		if json.Unmarshal(b, &f) == nil {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

func (s *Service) path(id, ext string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/\\.") {
		return "", errors.New("invalid id")
	}
	return filepath.Join(s.dir, id+ext), nil
}

// Upload stores a WAV (any rate/channels), pre-encoded to AMBE for playout.
func (s *Service) Upload(name string, wav []byte) (File, error) {
	pcm, err := audio.Decode(wav)
	if err != nil {
		return File{}, err
	}
	if len(pcm) < audio.Rate/4 {
		return File{}, errors.New("audio shorter than 0.25 s")
	}
	if len(pcm) > audio.Rate*audio.MaxSeconds {
		return File{}, errors.New("audio longer than 10 minutes")
	}
	frames, err := s.e.EncodePCM(pcm)
	if err != nil {
		return File{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Announcement"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	f := File{ID: store.NewID(), Name: name, DurationMs: int64(len(pcm)) * 1000 / audio.Rate, Created: time.Now().UTC()}
	amb := make([]byte, 0, 9*len(frames))
	for _, fr := range frames {
		amb = append(amb, fr[:]...)
	}
	meta, _ := json.Marshal(f)
	for ext, data := range map[string][]byte{".wav": audio.EncodeWAV(pcm), ".ambe": amb, ".json": meta} {
		p, _ := s.path(f.ID, ext)
		if err := sysutil.WriteFileAtomic(p, data, 0o640); err != nil {
			return File{}, err
		}
	}
	return f, nil
}

// Delete removes an uploaded file.
func (s *Service) Delete(id string) error {
	if _, err := s.path(id, ""); err != nil {
		return err
	}
	found := false
	for _, ext := range []string{".json", ".wav", ".ambe"} {
		p, _ := s.path(id, ext)
		if os.Remove(p) == nil {
			found = true
		}
	}
	if !found {
		return errors.New("not found")
	}
	return nil
}

// WAVPath returns the preview file of an upload.
func (s *Service) WAVPath(id string) (string, error) {
	p, err := s.path(id, ".wav")
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("not found")
	}
	return p, nil
}

func (s *Service) frames(id string) ([][9]byte, error) {
	p, err := s.path(id, ".ambe")
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("not found")
	}
	out := make([][9]byte, len(b)/9)
	for i := range out {
		copy(out[i][:], b[9*i:])
	}
	return out, nil
}

// Speak synthesises text into 8 kHz PCM with the configured (or given) voice.
func (s *Service) Speak(ctx context.Context, text, voice string) ([]int16, error) {
	if voice == "" {
		voice = s.cfg().Voice
	}
	return s.tts.Speak(ctx, s.Expand(text, time.Now()), voice)
}

// PlayRequest describes an on-air playout.
type PlayRequest struct {
	File    string `json:"file"`
	Text    string `json:"text"`
	Voice   string `json:"voice"`
	Channel string `json:"channel"`
	Dst     uint32 `json:"dst"`
	Group   bool   `json:"group"`
	// Notify, if set, is told when the transmission starts ("onair"), when it
	// is over ("done") or why it did not (fully) take place.
	Notify func(state string, err error) `json:"-"`
}

// Play prepares the audio and transmits it in the background. It returns once
// the audio is ready; the transmission waits up to 60 s for a free channel.
func (s *Service) Play(req PlayRequest, user string) (Playout, error) {
	frames, label, err := s.prepare(req)
	if err != nil {
		return Playout{}, err
	}
	ch := s.channel(req.Channel)
	if ch == "" {
		return Playout{}, errors.New("no channel available")
	}
	dur := time.Duration(len(frames)) * 20 * time.Millisecond
	p := s.startNotify(ch, label, req.File, req.Dst, req.Group, user, dur, frames, 60*time.Second, req.Notify)
	s.e.Store().Audit(user, "announcement", ch, label)
	return p, nil
}

// start runs a playout in the background and tracks it so it can be stopped.
func (s *Service) start(ch, label, file string, dst uint32, group bool, user string, dur time.Duration, frames [][9]byte, wait time.Duration) Playout {
	return s.startNotify(ch, label, file, dst, group, user, dur, frames, wait, nil)
}

func (s *Service) startNotify(ch, label, file string, dst uint32, group bool, user string, dur time.Duration, frames [][9]byte, wait time.Duration, notify func(string, error)) Playout {
	if notify == nil {
		notify = func(string, error) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Playout{ID: store.NewID(), Label: label, File: file, Channel: ch, Dst: dst, Group: group, State: "waiting",
		Queued: time.Now().UTC(), DurationMs: dur.Milliseconds(), User: user, cancel: cancel}
	s.mu.Lock()
	s.active[p.ID] = p
	snap := *p
	s.mu.Unlock()
	s.publish()
	go func() {
		defer cancel()
		who := label
		if user != "" {
			who = user + ": " + label
		}
		err := s.e.AnnounceNotify(ctx, ch, who, dst, group, frames, wait, func() {
			s.mu.Lock()
			now := time.Now().UTC()
			p.State, p.Started = "onair", &now
			s.mu.Unlock()
			s.publish()
			notify("onair", nil)
		})
		s.mu.Lock()
		delete(s.active, p.ID)
		s.mu.Unlock()
		s.publish()
		switch {
		case errors.Is(err, context.Canceled):
			s.log.Info("announcement stopped", "what", label)
			notify("failed", errors.New("stopped"))
		case err != nil:
			s.log.Warn("announcement not transmitted", "what", label, "err", err)
			notify("failed", err)
		default:
			notify("done", nil)
		}
	}()
	return snap
}

// Active lists queued and running playouts.
func (s *Service) Active() []Playout {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Playout{}
	for _, p := range s.active {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Queued.Before(out[j].Queued) })
	return out
}

// Stop ends one playout (id) or all of them (id == "").
func (s *Service) Stop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		for _, p := range s.active {
			p.cancel()
		}
		return nil
	}
	p, ok := s.active[id]
	if !ok {
		return errors.New("not playing")
	}
	p.cancel()
	return nil
}

func (s *Service) publish() { s.e.Emit("announcements", s.Active()) }

func (s *Service) prepare(req PlayRequest) ([][9]byte, string, error) {
	if req.File != "" {
		fr, err := s.frames(req.File)
		if err != nil {
			return nil, "", err
		}
		name := req.File
		for _, f := range s.Files() {
			if f.ID == req.File {
				name = f.Name
			}
		}
		return fr, name, nil
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, "", errors.New("file or text required")
	}
	pcm, err := s.Speak(context.Background(), req.Text, req.Voice)
	if err != nil {
		return nil, "", err
	}
	fr, err := s.e.EncodePCM(pcm)
	label := req.Text
	if r := []rune(label); len(r) > 40 {
		label = string(r[:40]) + "…"
	}
	return fr, "TTS " + label, err
}

func (s *Service) channel(want string) string {
	chans := s.e.Channels()
	for _, c := range chans {
		if c.ID == want {
			return c.ID
		}
	}
	if len(chans) > 0 {
		return chans[0].ID
	}
	return ""
}

// ---- templates ----

var (
	deWeekdays = []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	deMonths   = []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
)

func (s *Service) german() bool {
	v := s.cfg().Voice
	if v == "" {
		if vs := s.tts.Voices(); len(vs) > 0 {
			v = vs[0].ID
		}
	}
	return strings.Contains(v, ":de")
}

// Expand fills {callsign}, {time}, {date}, {weekday} for speech.
func (s *Service) Expand(text string, t time.Time) string {
	cs := s.callsign()
	var tm, date, wd string
	if s.german() {
		if t.Minute() == 0 {
			tm = fmt.Sprintf("%d Uhr", t.Hour())
		} else {
			tm = fmt.Sprintf("%d Uhr %d", t.Hour(), t.Minute())
		}
		date = fmt.Sprintf("%d. %s %d", t.Day(), deMonths[t.Month()-1], t.Year())
		wd = deWeekdays[t.Weekday()]
	} else {
		tm = t.Format("15:04")
		date = t.Format("January 2, 2006")
		wd = t.Weekday().String()
	}
	r := strings.NewReplacer("{callsign}", spellCallsign(cs), "{time}", tm, "{date}", date, "{weekday}", wd)
	return r.Replace(text)
}

// spellCallsign separates letters so TTS reads "D L 1 A B C" instead of a word.
func spellCallsign(cs string) string {
	var b strings.Builder
	for i, r := range strings.ToUpper(cs) {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ---- scheduler ----

// Run executes the periodic announcements until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.tick(ctx, now)
		}
	}
}

func (s *Service) tick(ctx context.Context, now time.Time) {
	cfg := s.cfg()
	s.mu.Lock()
	if s.playing {
		s.mu.Unlock()
		return
	}
	var job *Periodic
	var kind, voice string
	if c := cfg.Clock; c.Enabled && c.IntervalMin > 0 && c.Dst != 0 {
		// Aligned to the wall clock: every N minutes past midnight.
		slot := now.Truncate(time.Duration(c.IntervalMin) * time.Minute)
		if now.Sub(slot) < 30*time.Second && s.lastClock.Before(slot) {
			s.lastClock = now
			job, kind = &c, "time"
		}
	}
	if job == nil {
		if id := cfg.ID; id.Enabled && id.IntervalMin > 0 && id.Dst != 0 && now.Sub(s.lastID) >= time.Duration(id.IntervalMin)*time.Minute {
			heard := true
			if id.OnlyAfterActivity && !s.lastID.IsZero() {
				heard = s.activitySince(s.lastID)
			}
			s.lastID = now
			if heard {
				job, kind = &id, "station ID"
			}
		}
	}
	if job == nil {
		for _, ev := range cfg.Events {
			if !ev.Enabled || ev.Dst == 0 || strings.TrimSpace(ev.Text) == "" {
				continue
			}
			slot, ok := ev.due(now)
			if !ok || !slot.After(s.lastEvent[ev.ID]) || slot.Before(s.started) {
				continue
			}
			s.lastEvent[ev.ID] = slot
			p := Periodic{Text: ev.Text, Dst: ev.Dst, Group: ev.Group}
			job, kind, voice = &p, eventLabel(ev), ev.Voice
			break
		}
	}
	if job == nil {
		s.mu.Unlock()
		return
	}
	s.playing = true
	s.mu.Unlock()
	go func(p Periodic, kind, voice string) {
		defer func() { s.mu.Lock(); s.playing = false; s.mu.Unlock() }()
		pcm, err := s.Speak(ctx, p.Text, voice)
		if err == nil {
			var fr [][9]byte
			if fr, err = s.e.EncodePCM(pcm); err == nil {
				dur := time.Duration(len(fr)) * 20 * time.Millisecond
				pl := s.start(s.channel(cfg.Channel), kind, "", p.Dst, p.Group, "", dur, fr, 2*time.Minute)
				// Keep the scheduler from overlapping with its own playout.
				for {
					s.mu.Lock()
					_, running := s.active[pl.ID]
					s.mu.Unlock()
					if !running || ctx.Err() != nil {
						break
					}
					time.Sleep(500 * time.Millisecond)
				}
			}
		}
		if err != nil {
			s.log.Warn("scheduled announcement skipped", "kind", kind, "err", err)
		}
	}(*job, kind, voice)
}

// eventGrace is how late a scheduled event may still go out (busy channel,
// another announcement running).
const eventGrace = 5 * time.Minute

// due returns the most recent scheduled slot of the event at or before now,
// if it lies within the grace period.
func (ev Event) due(now time.Time) (time.Time, bool) {
	loc := now.Location()
	var slot time.Time
	switch ev.Repeat {
	case "once":
		t, err := time.ParseInLocation("2006-01-02T15:04", ev.At, loc)
		if err != nil {
			return time.Time{}, false
		}
		slot = t
	case "interval":
		if ev.IntervalMin <= 0 {
			return time.Time{}, false
		}
		y, m, d := now.Date()
		midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
		step := time.Duration(ev.IntervalMin) * time.Minute
		slot = midnight.Add(now.Sub(midnight) / step * step)
	default: // daily
		hm, err := time.ParseInLocation("15:04", ev.Time, loc)
		if err != nil {
			return time.Time{}, false
		}
		y, m, d := now.Date()
		slot = time.Date(y, m, d, hm.Hour(), hm.Minute(), 0, 0, loc)
		if slot.After(now) {
			slot = slot.AddDate(0, 0, -1)
		}
		if len(ev.Days) > 0 {
			ok := false
			for _, wd := range ev.Days {
				if int(slot.Weekday()) == wd {
					ok = true
				}
			}
			if !ok {
				return time.Time{}, false
			}
		}
	}
	if slot.After(now) || now.Sub(slot) > eventGrace {
		return time.Time{}, false
	}
	return slot, true
}

func eventLabel(ev Event) string {
	if ev.Name != "" {
		return ev.Name
	}
	t := ev.Text
	if len(t) > 30 {
		t = t[:30] + "…"
	}
	return "TTS " + t
}

// Trigger runs a scheduled announcement now: what is "id" (station ID),
// "clock" (time and date) or "event" (with the event's id).
func (s *Service) Trigger(what, id, user string) (Playout, error) {
	cfg := s.cfg()
	req := PlayRequest{Channel: cfg.Channel}
	label := ""
	switch what {
	case "id":
		req.Text, req.Dst, req.Group, label = cfg.ID.Text, cfg.ID.Dst, cfg.ID.Group, "station ID"
	case "clock":
		req.Text, req.Dst, req.Group, label = cfg.Clock.Text, cfg.Clock.Dst, cfg.Clock.Group, "time"
	case "event":
		found := false
		for _, ev := range cfg.Events {
			if ev.ID == id {
				req.Text, req.Voice, req.Dst, req.Group, label = ev.Text, ev.Voice, ev.Dst, ev.Group, eventLabel(ev)
				found = true
			}
		}
		if !found {
			return Playout{}, errors.New("no such event (save the schedule first)")
		}
	default:
		return Playout{}, errors.New("unknown announcement")
	}
	if strings.TrimSpace(req.Text) == "" {
		return Playout{}, errors.New("announcement has no text")
	}
	if req.Dst == 0 {
		return Playout{}, errors.New("announcement has no target talkgroup or radio")
	}
	frames, _, err := s.prepare(req)
	if err != nil {
		return Playout{}, err
	}
	ch := s.channel(req.Channel)
	if ch == "" {
		return Playout{}, errors.New("no channel available")
	}
	if what == "id" {
		s.mu.Lock()
		s.lastID = time.Now()
		s.mu.Unlock()
	}
	dur := time.Duration(len(frames)) * 20 * time.Millisecond
	p := s.start(ch, label, "", req.Dst, req.Group, user, dur, frames, 60*time.Second)
	s.e.Store().Audit(user, "announcement", ch, label+" (manual)")
	return p, nil
}

func (s *Service) activitySince(t time.Time) bool {
	calls, err := s.e.Store().Calls(store.CallQuery{Since: t, Limit: 20})
	if err != nil {
		return true
	}
	for _, c := range calls {
		if c.Origin != "dispatcher" {
			return true
		}
	}
	return false
}
