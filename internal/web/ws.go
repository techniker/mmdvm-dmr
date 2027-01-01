package web

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

var publicEvents = map[string]bool{"channel": true, "call_start": true, "call_end": true}

func (s *Server) accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{}) // same-origin enforced by default
}

// sessionCheck is how often open connections look at their session again.
const sessionCheck = 5 * time.Second

// watchSession calls cancel once the session of u ended (sign-out, new
// password, account removed) or its role changed, or, for an anonymous viewer
// (u is nil), once the public dashboard is switched off. The client reconnects
// and gets what it is allowed to have then.
func (s *Server) watchSession(ctx context.Context, cancel func(), r *http.Request, u *model.User, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ok := false
			if u == nil {
				ok = s.node.PublicDashboard()
			} else if now := s.user(r); now != nil {
				ok = now.Role == u.Role
			}
			if !ok {
				cancel()
				return
			}
		}
	}
}

// events streams engine events as JSON.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	public := u == nil
	if public && !s.node.PublicDashboard() {
		writeJSON(w, 401, map[string]string{"error": "login required"})
		return
	}
	admin := isAdmin(u)
	c, err := s.accept(w, r)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(c.CloseRead(r.Context()))
	defer cancel()
	go s.watchSession(ctx, cancel, r, u, s.sessionCheck)
	sub := s.e.Subscribe()
	defer s.e.Unsubscribe(sub)

	write := func(ev model.Event) error {
		b, _ := json.Marshal(ev)
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return c.Write(wctx, websocket.MessageText, b)
	}
	if err := write(model.Event{Type: "hello", Data: map[string]any{"channels": visibleChannels(s.e.Channels(), u)}}); err != nil {
		return
	}
	sys := time.NewTicker(10 * time.Second)
	defer sys.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sys.C:
			if admin {
				if write(model.Event{Type: "system", Data: s.node.System()}) != nil {
					return
				}
			} else if c.Ping(ctx) != nil {
				return
			}
		case ev, ok := <-sub:
			if !ok {
				return
			}
			if !admin {
				if ev, ok = visibleEvent(ev); !ok {
					continue
				}
			}
			if public && !publicEvents[ev.Type] {
				continue
			}
			if public {
				ev = redact(ev)
			}
			if write(ev) != nil {
				return
			}
		}
	}
}

// redact strips details anonymous viewers should not see.
func redact(ev model.Event) model.Event {
	switch d := ev.Data.(type) {
	case model.Call:
		d.Notes, d.Tags, d.Position, d.Dispatcher, d.SrcName = "", nil, nil, "", ""
		ev.Data = d
	case model.Channel:
		d.Owner = "" // a user name, or the text of an announcement
		ev.Data = d
	}
	return ev
}

// audioWS carries live PCM and PTT control.
func (s *Server) audioWS(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	if u == nil || model.RoleRank(u.Role) < model.RoleRank("viewer") {
		writeJSON(w, 401, map[string]string{"error": "login required"})
		return
	}
	c, err := s.accept(w, r)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(64 * 1024)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	go s.watchSession(ctx, cancel, r, u, s.sessionCheck)

	l := s.e.AddListener()
	defer s.e.RemoveListener(l)

	out := make(chan []byte, 16) // control messages
	var ptt *engine.PTT
	// mine is this console's latest transmission. It outlives ptt because
	// decoded audio of a transmission trails the key release.
	var mine atomic.Pointer[engine.PTT]
	defer func() {
		if ptt != nil {
			ptt.Release()
		}
	}()
	sendCtl := func(v any) {
		b, _ := json.Marshal(v)
		select {
		case out <- b:
		default:
		}
	}

	// writer
	go func() {
		defer cancel()
		buf := make([]byte, 4+vocoder.FrameSamples*2)
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-out:
				if c.Write(ctx, websocket.MessageText, b) != nil {
					return
				}
			case f := <-l.C:
				if f.Flags&engine.FrameRestricted != 0 && !isAdmin(u) {
					continue
				}
				binary.LittleEndian.PutUint16(buf[0:], uint16(f.Idx))
				flags := f.Flags
				if f.From(mine.Load()) {
					flags |= engine.FrameOwn
				}
				binary.LittleEndian.PutUint16(buf[2:], flags)
				for i, v := range f.PCM {
					binary.LittleEndian.PutUint16(buf[4+2*i:], uint16(v))
				}
				if c.Write(ctx, websocket.MessageBinary, buf) != nil {
					return
				}
			}
		}
	}()

	var pttEnded <-chan string
	pcm := make([]int16, vocoder.FrameSamples)
	type ctlMsg struct {
		Type     string `json:"type"`
		Channels []int  `json:"channels"`
		Channel  string `json:"channel"`
		Dst      uint32 `json:"dst"`
		Group    bool   `json:"group"`
	}
	reads := make(chan struct {
		typ  websocket.MessageType
		data []byte
	})
	go func() {
		defer cancel()
		for {
			t, d, err := c.Read(ctx)
			if err != nil {
				return
			}
			select {
			case reads <- struct {
				typ  websocket.MessageType
				data []byte
			}{t, d}:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case reason := <-pttEnded:
			ptt, pttEnded = nil, nil
			sendCtl(map[string]string{"type": "ptt_ended", "reason": reason})
		case m := <-reads:
			if m.typ == websocket.MessageBinary {
				if ptt != nil && len(m.data) >= vocoder.FrameSamples*2 {
					for i := range pcm {
						pcm[i] = int16(binary.LittleEndian.Uint16(m.data[2*i:]))
					}
					ptt.Audio(pcm)
				}
				continue
			}
			var msg ctlMsg
			if json.Unmarshal(m.data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "listen":
				l.SetChannels(msg.Channels)
				for _, idx := range msg.Channels {
					s.e.EnsureDecoding(idx)
				}
			case "ptt_request":
				if model.RoleRank(u.Role) < model.RoleRank("dispatcher") {
					sendCtl(map[string]string{"type": "ptt_denied", "reason": "insufficient role"})
					continue
				}
				if ptt != nil {
					sendCtl(map[string]string{"type": "ptt_granted", "channel": ptt.Channel()})
					continue
				}
				p, err := s.e.RequestPTT(msg.Channel, u.Username, msg.Dst, msg.Group)
				if err != nil {
					sendCtl(map[string]string{"type": "ptt_denied", "reason": err.Error()})
					continue
				}
				ptt, pttEnded = p, p.Ended()
				mine.Store(p)
				sendCtl(map[string]string{"type": "ptt_granted", "channel": msg.Channel})
			case "ptt_release":
				if ptt != nil {
					ptt.Release()
				}
			case "ping":
				if ptt != nil {
					ptt.Ping()
				}
			}
		}
	}
}
