package mqtt

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/model"
)

const (
	maxOpen    = 200 // requests waiting for an answer over the air
	maxSpeech  = 5   // announcements waiting or on air
	maxSpoken  = 500 // characters
	maxPayload = 8192
)

// result is the answer to a request, published once per state change.
type result struct {
	Request string    `json:"request"` // message, alert, speech, or the queried parameter
	Ref     string    `json:"ref,omitempty"`
	ID      string    `json:"id,omitempty"`
	State   string    `json:"state"`
	Error   string    `json:"error,omitempty"`
	Result  any       `json:"result,omitempty"`
	TS      time.Time `json:"ts"`
}

// request is an open request.
type request struct {
	topic string
	res   result
}

// params is a request payload: JSON, or plain text for the main field.
type params struct {
	Text      string `json:"text"`
	Parameter string `json:"parameter"`
	Voice     string `json:"voice"`
	Channel   string `json:"channel"`
	Ref       string `json:"ref"`
}

func parse(payload []byte) (params, error) {
	var p params
	s := strings.TrimSpace(string(payload))
	if len(payload) > maxPayload {
		return p, errors.New("payload too large")
	}
	if strings.HasPrefix(s, "{") {
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			return p, fmt.Errorf("invalid JSON: %w", err)
		}
		return p, nil
	}
	p.Text, p.Parameter = s, s
	return p, nil
}

// handle runs a request: <base>/<radio|talkgroup>/<id>/send/<what>,
// <base>/radio/<id>/get or <base>/speech/stop.
func (b *Bridge) handle(topic string, payload []byte) {
	b.mu.Lock()
	rest := strings.TrimPrefix(topic, b.base+"/")
	b.mu.Unlock()
	if rest == "speech/stop" {
		_ = b.ann.Stop("")
		return
	}
	t := strings.Split(rest, "/")
	if len(t) < 3 {
		return
	}
	what := t[len(t)-1]
	r := &request{topic: t[0] + "/" + t[1] + "/result", res: result{Request: what}}
	n, err := strconv.ParseUint(t[1], 10, 32)
	if err != nil || n == 0 || n > 0xFFFFFF {
		b.log.Warn("mqtt request ignored: no valid ID", "topic", topic)
		return
	}
	id, group := uint32(n), t[0] == "talkgroup"
	p, err := parse(payload)
	r.res.Ref = p.Ref
	if err != nil {
		b.fail(r, err)
		return
	}
	switch {
	case what == "get":
		b.get(r, id, p)
	case what == "message":
		b.track(r, func() (string, string, error) {
			m, err := b.eng.SendMessage(id, group, p.Text, user)
			return m.ID, m.State, err
		})
	case what == "alert" && !group:
		b.command(r, "call_alert", id)
	case what == "speech":
		b.speak(r, id, group, p)
	default:
		b.fail(r, errors.New("unknown request"))
	}
}

// track starts something that reports its progress as events. The lock keeps
// an event from being handled before its request is registered.
func (b *Bridge) track(r *request, start func() (id, state string, err error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.refs) >= maxOpen {
		b.failLocked(r, errors.New("too many open requests"))
		return
	}
	id, state, err := start()
	if err != nil {
		b.failLocked(r, err)
		return
	}
	r.res.ID, r.res.State = id, state
	if state != "delivered" {
		b.refs[id] = r
	}
	b.replyLocked(r)
}

// progress reports a new state of an open request.
func (b *Bridge) progress(id, state string, res any, final bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.refs[id]
	if !ok {
		return // started at the console
	}
	if final {
		delete(b.refs, id)
	}
	if r.res.State == state && res == nil {
		return
	}
	r.res.State, r.res.Result = state, res
	b.replyLocked(r)
}

func (b *Bridge) replyLocked(r *request) {
	r.res.TS = time.Now().UTC()
	b.sendLocked(r.topic, false, r.res)
}

func (b *Bridge) reply(r *request, state string, res any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r.res.State, r.res.Result = state, res
	b.replyLocked(r)
}

func (b *Bridge) fail(r *request, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failLocked(r, err)
}

func (b *Bridge) failLocked(r *request, err error) {
	r.res.State, r.res.Error = "failed", err.Error()
	b.replyLocked(r)
}

func (b *Bridge) command(r *request, typ string, id uint32) {
	b.track(r, func() (string, string, error) {
		c, err := b.eng.SendCommand(typ, id, nil, user)
		return c.ID, c.State, err
	})
}

// onAir maps the parameters a radio is asked for over the air.
var onAir = []struct{ name, command string }{{"online", "radio_check"}, {"position", "locate"}, {"battery", "battery"}}

// get answers a query: online, position and battery ask the radio, any other
// parameter comes from what the node knows. Without a parameter, or with
// "all", it does both.
func (b *Bridge) get(r *request, id uint32, p params) {
	name := strings.TrimSpace(p.Parameter)
	all := name == "" || name == "all"
	for _, q := range onAir {
		if all || name == q.name {
			b.command(&request{topic: r.topic, res: result{Request: q.name, Ref: p.Ref}}, q.command, id)
		}
	}
	if !all {
		for _, q := range onAir {
			if name == q.name {
				return
			}
		}
	}
	r.res.Request = name
	if all {
		r.res.Request = "state"
	}
	s, ok := b.eng.Store().Subscriber(id)
	if !ok {
		b.fail(r, errors.New("radio not known"))
		return
	}
	if r.res.Request == "state" {
		b.reply(r, "ok", s)
		return
	}
	v, known := field(s, name)
	if !known {
		b.fail(r, errors.New("unknown parameter"))
		return
	}
	b.reply(r, "ok", v)
}

// field returns one directory field by its JSON name; nil when it is not set.
func field(s model.Subscriber, name string) (any, bool) {
	switch name {
	case "id":
		return s.ID, true
	case "callsign":
		return s.Callsign, true
	case "name":
		return s.Name, true
	case "unit":
		return s.Unit, true
	case "notes":
		return s.Notes, true
	case "vendor":
		return s.Vendor, true
	case "lastSeen":
		return s.LastSeen, true
	case "lastChannel":
		return s.LastChannel, true
	case "inhibited":
		return s.Inhibited, true
	}
	return nil, false
}

// speak has a text spoken to a talkgroup or, as a private call, to a radio.
func (b *Bridge) speak(r *request, id uint32, group bool, p params) {
	switch {
	case strings.TrimSpace(p.Text) == "":
		b.fail(r, errors.New("text required"))
		return
	case len([]rune(p.Text)) > maxSpoken:
		b.fail(r, fmt.Errorf("text longer than %d characters", maxSpoken))
		return
	case len(b.ann.Active()) >= maxSpeech:
		b.fail(r, errors.New("too many announcements waiting"))
		return
	}
	ch, err := b.speechChannel(p.Channel, id, group)
	if err != nil {
		b.fail(r, err)
		return
	}
	select {
	case b.speech <- struct{}{}:
	default:
		b.fail(r, errors.New("busy with other speech, try again"))
		return
	}
	go func() { // synthesis takes seconds
		defer func() { <-b.speech }()
		b.reply(r, "queued", nil)
		_, err := b.ann.Play(announce.PlayRequest{Text: p.Text, Voice: p.Voice, Channel: ch, Dst: id, Group: group,
			Notify: func(state string, err error) {
				if err != nil {
					b.fail(r, err)
					return
				}
				b.reply(r, state, nil)
			}}, user)
		if err != nil {
			b.fail(r, err)
		}
	}()
}

// speechChannel picks the channel: the requested one, the one the radio was
// last heard on, the timeslot of the talkgroup, or the one for scheduled
// announcements.
func (b *Bridge) speechChannel(want string, id uint32, group bool) (string, error) {
	chans := b.eng.Channels()
	has := func(ch string) bool {
		for _, c := range chans {
			if c.ID == ch {
				return true
			}
		}
		return false
	}
	if want != "" {
		if !has(want) {
			return "", errors.New("unknown channel")
		}
		return want, nil
	}
	if !group {
		if s, ok := b.eng.Store().Subscriber(id); ok && has(s.LastChannel) {
			return s.LastChannel, nil
		}
	} else {
		for _, tg := range b.eng.Config().Talkgroups {
			if tg.ID != id || tg.Slot == 0 {
				continue
			}
			for _, c := range chans {
				if c.Slot == tg.Slot && c.Online {
					return c.ID, nil
				}
			}
		}
	}
	return b.ann.Schedule().Channel, nil // empty: the first channel
}
