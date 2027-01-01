// Package web serves the REST/WebSocket API (docs/api.md) and the embedded UI.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/mqtt"
	"sixtopia.net/mmdvm-dmr/internal/pair"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// Node is implemented by the edge and hub nodes for mode-specific endpoints.
type Node interface {
	Mode() string // "edge" | "hub"
	Name() string
	Features() map[string]bool
	PublicDashboard() bool
	GetConfig() any
	// PutConfig validates, stores and applies a config document.
	PutConfig(raw json.RawMessage) (saved any, restartRequired bool, err error)
	Peers() []model.Peer
	System() map[string]any
	Reboot() error
	Restart() error
	WifiScan() ([]map[string]any, error)
	WifiStatus() map[string]any
	Log(lines int) []string
	Talkgroups() []model.Talkgroup
	SetTalkgroups([]model.Talkgroup) error
}

// homeNode has a talkgroup consoles return to after a call.
type homeNode interface {
	HomeTalkgroup() (tg uint32, afterSec int)
}

// profileApplier is implemented by nodes with a modem (edge).
type profileApplier interface {
	ApplyModemProfile(name string) error
}

// pagerNode is implemented by nodes that can send POCSAG pages (edge).
type pagerNode interface {
	PageSend(ric uint32, kind string, function uint8, text string, freq uint32, user string) (any, error)
	PageList() any
	PageSetup() any
}

// modemLive is implemented by nodes with a modem (edge): live hat status.
type modemLive interface {
	ModemLiveStatus(since int64) any
}

// autoTuner is implemented by nodes with a modem (edge).
type autoTuner interface {
	AutoTuneStatus() any
	ResetAutoTune() error
	SearchAutoTune() error
}

// Version is set by main.
var Version = "dev"

// Server is the HTTP front end.
type Server struct {
	e    *engine.Engine
	st   *store.Store
	node Node
	ui   fs.FS
	log  *slog.Logger
	mux  *http.ServeMux

	ann *announce.Service

	loginMu sync.Mutex // setup and first password
	logins  loginLimit
	// setupCode protects the creation of the first account (hub), "" = not needed.
	setupCode string

	pairing   pair.Offer
	pairTries loginLimit

	sessionCheck time.Duration // how often open WebSockets recheck their session
}

// New builds the handler tree.
func New(e *engine.Engine, node Node, ui fs.FS, log *slog.Logger) *Server {
	s := &Server{e: e, st: e.Store(), node: node, ui: ui, log: log, mux: http.NewServeMux(),
		sessionCheck: sessionCheck}
	if node.Mode() == "hub" && s.st.UserCount() == 0 {
		s.setupCode = pair.NewCode()
	}
	s.routes()
	s.pairingRoutes()
	return s
}

// SetMQTT enables the MQTT status endpoint.
func (s *Server) SetMQTT(status func() mqtt.Status) {
	s.mux.HandleFunc("GET /api/mqtt", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return status(), nil
	}))
}

// ServeHTTP implements http.Handler with basic security headers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	// OpenStreetMap's tile policy expects a referrer; send only the origin cross-site.
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "microphone=(self), geolocation=()")
	s.mux.ServeHTTP(w, r)
}

type handler func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error)

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func errCode(code int, msg string) error { return httpError{code, msg} }

// user returns the signed-in user. An account that still has the factory
// password counts as not signed in, so every handler refuses it by default;
// the few that must serve it (info, password change) use session instead.
func (s *Server) user(r *http.Request) *model.User {
	u := s.session(r)
	if u != nil && u.MustChangePassword {
		return nil
	}
	return u
}

func (s *Server) session(r *http.Request) *model.User {
	_, u := s.sessionID(r)
	return u
}

// Names of the session cookie. With the __Host- prefix browsers accept it only
// from this very host, so no other site of the domain can put one in front of
// it. "sid" is the name used up to 0.1.44.
const (
	cookieSecure = "__Host-dmr-sid"
	cookiePlain  = "dmr-sid"
	cookieOld    = "sid"
)

// maxSessionCookies bounds how many cookies of a request are looked up.
const maxSessionCookies = 10

// sessionID finds the valid session among the cookies sent. A browser may send
// several of one name, for example one of another application under the same
// domain, and in any order.
func (s *Server) sessionID(r *http.Request) (string, *model.User) {
	tried := 0
	for _, name := range []string{cookieSecure, cookiePlain, cookieOld} {
		for _, ck := range r.CookiesNamed(name) {
			if tried++; tried > maxSessionCookies {
				return "", nil
			}
			if u, ok := s.st.Session(ck.Value); ok {
				return ck.Value, &u
			}
		}
	}
	return "", nil
}

// api wraps a handler with role checks and JSON encoding. role "" = anyone,
// "public" = anyone if the public dashboard is enabled, otherwise viewer.
func (s *Server) api(role string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.user(r)
		need := role
		if role == "public" {
			need = "viewer"
			if s.node.PublicDashboard() {
				need = ""
			}
		}
		if need != "" {
			if u == nil {
				writeJSON(w, 401, map[string]string{"error": "login required"})
				return
			}
			if model.RoleRank(u.Role) < model.RoleRank(need) {
				writeJSON(w, 403, map[string]string{"error": "insufficient role"})
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeJSON(w, 403, map[string]string{"error": "cross-origin request refused"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		v, err := h(w, r, u)
		if err != nil {
			var he httpError
			code := 400
			if errors.As(err, &he) {
				code = he.code
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, 200, v)
	}
}

// sameOrigin blocks cross-site state changes (cookies are SameSite=Strict too).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	o = strings.TrimPrefix(strings.TrimPrefix(o, "https://"), "http://")
	return o == r.Host
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errCode(400, "invalid JSON: "+err.Error())
	}
	return nil
}

func qInt(r *http.Request, k string) int {
	v, _ := strconv.Atoi(r.URL.Query().Get(k))
	return v
}

func qU32(r *http.Request, k string) uint32 {
	v, _ := strconv.ParseUint(r.URL.Query().Get(k), 10, 32)
	return uint32(v)
}

func pathU32(r *http.Request, k string) uint32 {
	v, _ := strconv.ParseUint(r.PathValue(k), 10, 32)
	return uint32(v)
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/info", s.api("", s.info))
	m.HandleFunc("POST /api/setup", s.api("", s.setup))
	m.HandleFunc("POST /api/login", s.api("", s.login))
	m.HandleFunc("POST /api/password", s.api("", s.firstPassword))
	m.HandleFunc("POST /api/logout", s.api("", s.logout))
	m.HandleFunc("GET /api/public/status", s.api("public", s.publicStatus))

	m.HandleFunc("GET /api/channels", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return visibleChannels(s.e.Channels(), u), nil
	}))
	m.HandleFunc("GET /api/calls", s.api("viewer", s.calls))
	m.HandleFunc("GET /api/calls/{id}", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		c, ok := s.visibleCall(r.PathValue("id"), u)
		if !ok {
			return nil, errCode(404, "not found")
		}
		return c, nil
	}))
	m.HandleFunc("GET /api/calls/{id}/audio.wav", s.audioWAV)
	m.HandleFunc("PUT /api/calls/{id}", s.api("dispatcher", s.updateCall))
	m.HandleFunc("GET /api/calls/count", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		calls, recs, err := s.st.CallCounts()
		return map[string]int{"calls": calls, "recordings": recs}, err
	}))
	m.HandleFunc("POST /api/calls/delete-all", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			Confirm   string `json:"confirm"`
			KeepCalls *bool  `json:"keepCalls"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Confirm != "DELETE" || req.KeepCalls == nil {
			return nil, errCode(400, `confirm must be "DELETE" and keepCalls must be set`)
		}
		n, err := s.e.DeleteAllCalls(*req.KeepCalls, u.Username)
		if err != nil {
			return nil, err
		}
		return map[string]int{"deleted": n}, nil
	}))
	m.HandleFunc("POST /api/calls/delete", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.IDs) == 0 || len(req.IDs) > 5000 {
			return nil, errCode(400, "1 to 5000 ids required")
		}
		ids := req.IDs
		if !isAdmin(u) {
			ids = nil
			for _, id := range req.IDs {
				if _, ok := s.visibleCall(id, u); ok {
					ids = append(ids, id)
				}
			}
		}
		return map[string]any{"deleted": nonNil(s.e.DeleteCalls(ids, u.Username))}, nil
	}))
	m.HandleFunc("GET /api/subscribers", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.st.Subscribers()
	}))
	m.HandleFunc("PUT /api/subscribers/{id}", s.api("dispatcher", s.updateSubscriber))
	m.HandleFunc("POST /api/subscribers/delete", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			IDs []uint32 `json:"ids"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.IDs) == 0 || len(req.IDs) > 5000 {
			return nil, errCode(400, "1 to 5000 ids required")
		}
		return map[string]any{"deleted": nonNil(s.e.DeleteSubscribers(req.IDs, u.Username))}, nil
	}))
	m.HandleFunc("GET /api/positions", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		since := time.Now().Add(-24 * time.Hour)
		if v := r.URL.Query().Get("since"); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				since = t
			}
		}
		lim := qInt(r, "limit")
		if lim <= 0 || lim > 5000 {
			lim = 1000
		}
		return s.st.Positions(qU32(r, "id"), since, lim)
	}))
	m.HandleFunc("GET /api/messages", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var g *bool
		if v := r.URL.Query().Get("group"); v != "" {
			b := v == "true" || v == "1"
			g = &b
		}
		return s.st.Messages(qU32(r, "peer"), g, qInt(r, "limit"))
	}))
	m.HandleFunc("POST /api/messages", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			Dst   uint32 `json:"dst"`
			Group bool   `json:"group"`
			Text  string `json:"text"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.e.SendMessage(req.Dst, req.Group, req.Text, u.Username)
	}))
	m.HandleFunc("POST /api/messages/delete", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		// Either ids (single messages) or peer+group (a whole thread).
		var req struct {
			IDs   []string `json:"ids"`
			Peer  uint32   `json:"peer"`
			Group bool     `json:"group"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		switch {
		case len(req.IDs) > 0 && len(req.IDs) <= 5000:
			return map[string]any{"deleted": len(s.e.DeleteMessages(req.IDs, u.Username))}, nil
		case req.Peer != 0:
			return map[string]any{"deleted": s.e.DeleteThread(req.Peer, req.Group, u.Username)}, nil
		}
		return nil, errCode(400, "ids or peer required")
	}))
	m.HandleFunc("GET /api/emergencies", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.e.Emergencies(r.URL.Query().Get("active") != "")
	}))
	m.HandleFunc("POST /api/emergencies/{id}/ack", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.e.AckEmergency(r.PathValue("id"), u.Username)
	}))
	m.HandleFunc("POST /api/emergencies/{id}/clear", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.e.ClearEmergency(r.PathValue("id"), u.Username)
	}))
	m.HandleFunc("GET /api/commands", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		l, err := s.st.Commands(qInt(r, "limit"))
		if err != nil || isAdmin(u) {
			return l, err
		}
		return slices.DeleteFunc(l, func(c model.Command) bool { return c.Type == "remote_monitor" }), nil
	}))
	m.HandleFunc("POST /api/commands", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			Type   string         `json:"type"`
			Target uint32         `json:"target"`
			Params map[string]any `json:"params"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		switch req.Type {
		case "inhibit", "uninhibit", "remote_monitor":
			if model.RoleRank(u.Role) < model.RoleRank("admin") {
				return nil, httpError{403, "insufficient role"}
			}
		}
		return s.e.SendCommand(req.Type, req.Target, req.Params, u.Username)
	}))
	m.HandleFunc("GET /api/talkgroups", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.Talkgroups(), nil
	}))
	m.HandleFunc("PUT /api/talkgroups", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var tgs []model.Talkgroup
		if err := decode(r, &tgs); err != nil {
			return nil, err
		}
		if err := s.node.SetTalkgroups(tgs); err != nil {
			return nil, err
		}
		s.st.Audit(u.Username, "talkgroups", "", "")
		s.e.Emit("settings", nil)
		return s.node.Talkgroups(), nil
	}))
	m.HandleFunc("GET /api/peers", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.Peers(), nil
	}))
	m.HandleFunc("GET /api/config", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.GetConfig(), nil
	}))
	m.HandleFunc("PUT /api/config", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var raw json.RawMessage
		if err := decode(r, &raw); err != nil {
			return nil, err
		}
		saved, restart, err := s.node.PutConfig(raw)
		if err != nil {
			return nil, err
		}
		s.st.Audit(u.Username, "config", "", "")
		s.e.Emit("settings", nil) // consoles read /api/info again
		if restart {
			return map[string]any{"config": saved, "restartRequired": true}, nil
		}
		return saved, nil
	}))
	m.HandleFunc("GET /api/modem/autotune", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		at, ok := s.node.(autoTuner)
		if !ok {
			return nil, errCode(http.StatusNotFound, "this node has no modem")
		}
		return at.AutoTuneStatus(), nil
	}))
	m.HandleFunc("POST /api/modem/autotune/reset", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		at, ok := s.node.(autoTuner)
		if !ok {
			return nil, errCode(http.StatusNotFound, "this node has no modem")
		}
		if err := at.ResetAutoTune(); err != nil {
			return nil, err
		}
		s.st.Audit(u.Username, "autotune_reset", "", "")
		return at.AutoTuneStatus(), nil
	}))
	m.HandleFunc("GET /api/pocsag/pages", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		pn, ok := s.node.(pagerNode)
		if !ok {
			return nil, errCode(http.StatusNotFound, "paging is not available on this node")
		}
		return pn.PageList(), nil
	}))
	m.HandleFunc("GET /api/pocsag/setup", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		pn, ok := s.node.(pagerNode)
		if !ok {
			return nil, errCode(http.StatusNotFound, "paging is not available on this node")
		}
		return pn.PageSetup(), nil
	}))
	m.HandleFunc("POST /api/pocsag/pages", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		pn, ok := s.node.(pagerNode)
		if !ok {
			return nil, errCode(http.StatusNotFound, "paging is not available on this node")
		}
		var req struct {
			RIC      uint32 `json:"ric"`
			Kind     string `json:"kind"`
			Function uint8  `json:"function"`
			Text     string `json:"text"`
			Freq     uint32 `json:"frequency"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Text) > 240 {
			return nil, errCode(http.StatusBadRequest, "message too long (240 characters at most)")
		}
		rec, err := pn.PageSend(req.RIC, req.Kind, req.Function, req.Text, req.Freq, u.Username)
		s.st.Audit(u.Username, "page", strconv.FormatUint(uint64(req.RIC), 10), req.Kind+" @ "+strconv.FormatUint(uint64(req.Freq), 10)+" Hz: "+req.Text)
		if err != nil {
			return nil, errCode(http.StatusConflict, err.Error())
		}
		return rec, nil
	}))
	m.HandleFunc("GET /api/modem/live", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		ml, ok := s.node.(modemLive)
		if !ok {
			return nil, errCode(http.StatusNotFound, "this node has no modem")
		}
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		return ml.ModemLiveStatus(since), nil
	}))
	m.HandleFunc("POST /api/modem/autotune/search", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		at, ok := s.node.(autoTuner)
		if !ok {
			return nil, errCode(http.StatusNotFound, "this node has no modem")
		}
		if err := at.SearchAutoTune(); err != nil {
			return nil, errCode(http.StatusConflict, err.Error())
		}
		s.st.Audit(u.Username, "autotune_search", "", "")
		return at.AutoTuneStatus(), nil
	}))
	m.HandleFunc("POST /api/modem/profile", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		pa, ok := s.node.(profileApplier)
		if !ok {
			return nil, errCode(http.StatusNotFound, "this node has no modem")
		}
		var req struct {
			Name string `json:"name"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if strings.TrimSpace(req.Name) == "" {
			return nil, errCode(http.StatusBadRequest, "profile name required")
		}
		if err := pa.ApplyModemProfile(req.Name); err != nil {
			return nil, err
		}
		s.st.Audit(u.Username, "modem_profile", req.Name, "")
		return s.node.GetConfig(), nil
	}))
	m.HandleFunc("GET /api/users", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.st.Users()
	}))
	m.HandleFunc("POST /api/users", s.api("admin", s.putUser))
	m.HandleFunc("PUT /api/users/{name}", s.api("admin", s.putUser))
	m.HandleFunc("DELETE /api/users/{name}", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		name := r.PathValue("name")
		if name == u.Username {
			return nil, errors.New("you cannot delete yourself")
		}
		s.st.Audit(u.Username, "user_delete", name, "")
		return nil, s.st.DeleteUser(name)
	}))
	m.HandleFunc("GET /api/system", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.System(), nil
	}))
	m.HandleFunc("POST /api/system/reboot", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		s.st.Audit(u.Username, "reboot", "", "")
		return nil, s.node.Reboot()
	}))
	m.HandleFunc("POST /api/system/restart", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		s.st.Audit(u.Username, "restart", "", "")
		return nil, s.node.Restart()
	}))
	m.HandleFunc("GET /api/wifi/scan", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.WifiScan()
	}))
	m.HandleFunc("GET /api/wifi/status", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return s.node.WifiStatus(), nil
	}))
	m.HandleFunc("GET /api/log", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		n := qInt(r, "lines")
		if n <= 0 || n > 2000 {
			n = 200
		}
		return s.node.Log(n), nil
	}))
	m.HandleFunc("GET /api/ws", s.events)
	m.HandleFunc("GET /api/audio", s.audioWS)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]string{"error": "unknown endpoint"})
	})
	m.Handle("/", s.static())
}

func (s *Server) info(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	u := s.session(r)
	home := map[string]any{"talkgroup": 0, "afterSec": 0}
	if hn, ok := s.node.(homeNode); ok && u != nil {
		home["talkgroup"], home["afterSec"] = hn.HomeTalkgroup()
	}
	return map[string]any{
		"home": home,
		"mode": s.node.Mode(), "name": s.node.Name(), "version": Version,
		"setupRequired":   s.st.UserCount() == 0,
		"setupCode":       s.SetupCode() != "",
		"publicDashboard": s.node.PublicDashboard(),
		"features":        s.node.Features(),
		"user":            u,
	}, nil
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, sid string, maxAge int) {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	name := cookiePlain
	if secure {
		name = cookieSecure
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: sid, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: secure, MaxAge: maxAge})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	var req struct{ Username, Password, Code string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.st.UserCount() > 0 {
		return nil, errCode(409, "setup already done")
	}
	if s.setupCode != "" {
		giveBack, ok := s.logins.take(clientKey(r))
		if !ok {
			return nil, errCode(429, "too many attempts, try again later")
		}
		if !pair.Equal(req.Code, s.setupCode) {
			return nil, errCode(403, "wrong setup code; the current one is in the log of the hub")
		}
		giveBack()
	}
	if err := s.st.PutUser(req.Username, req.Password, "admin"); err != nil {
		return nil, err
	}
	s.setupCode = ""
	sid, err := s.st.NewSession(req.Username, 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	s.setCookie(w, r, sid, 30*24*3600)
	s.st.Audit(req.Username, "setup", "", "")
	return model.User{Username: req.Username, Role: "admin"}, nil
}

// firstPassword replaces the factory password of a fresh device.
func (s *Server) firstPassword(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	var req struct{ Password string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	u := s.session(r)
	if u == nil {
		return nil, errCode(401, "login required")
	}
	if !u.MustChangePassword {
		return nil, errCode(409, "the default password was already changed")
	}
	if req.Password == "" {
		return nil, errCode(400, "password required")
	}
	sid, _ := s.sessionID(r)
	if sid == "" {
		return nil, errCode(401, "login required")
	}
	// Anyone else who signed in with the well-known password is signed out.
	if err := s.st.SetFirstPassword(req.Password, sid); err != nil {
		return nil, err
	}
	s.st.Audit(u.Username, "first_password", u.Username, "")
	return model.User{Username: u.Username, Role: u.Role}, nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	var req struct{ Username, Password string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	// Counted before the password is checked, or parallel guesses would all
	// pass; given back after a successful login.
	giveBack, ok := s.logins.take(clientKey(r))
	if !ok {
		return nil, errCode(429, "too many failed logins, try again later")
	}
	sid, role, ok, err := s.st.Login(req.Username, req.Password, 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errCode(401, "invalid username or password")
	}
	giveBack()
	s.setCookie(w, r, sid, 30*24*3600)
	return model.User{Username: req.Username, Role: role}, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	for range maxSessionCookies { // every session this browser holds, or an older one would take over
		sid, _ := s.sessionID(r)
		if sid == "" {
			break
		}
		s.st.DeleteSession(sid)
	}
	s.setCookie(w, r, "", -1)
	return nil, nil
}

func (s *Server) publicStatus(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
	last := s.e.LastHeard(20)
	type heard struct {
		Src        uint32    `json:"src"`
		Callsign   string    `json:"callsign,omitempty"`
		Dst        uint32    `json:"dst"`
		DstName    string    `json:"dstName,omitempty"`
		Type       string    `json:"type"`
		Channel    string    `json:"channel"`
		Start      time.Time `json:"start"`
		DurationMs int64     `json:"durationMs"`
		BER        *float64  `json:"ber,omitempty"`
		Origin     string    `json:"origin"`
	}
	lh := make([]heard, 0, len(last))
	for _, c := range last {
		lh = append(lh, heard{c.Src, c.SrcCallsign, c.Dst, c.DstName, c.Type, c.Channel, c.Start, c.DurationMs, c.BER, c.Origin})
	}
	active := 0
	if subs, err := s.st.Subscribers(); err == nil {
		for _, sub := range subs {
			if sub.LastSeen != nil && time.Since(*sub.LastSeen) < 24*time.Hour {
				active++
			}
		}
	}
	peersOnline := 0
	for _, p := range s.node.Peers() {
		if p.Online {
			peersOnline++
		}
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	return map[string]any{
		"name": s.node.Name(), "mode": s.node.Mode(),
		"uptimeSec": int(time.Since(s.e.Started()).Seconds()),
		"channels":  visibleChannels(s.e.Channels(), nil), "lastHeard": lh,
		"stats": map[string]int{"callsToday": s.st.CallsSince(day), "activeRadios": active, "peersOnline": peersOnline},
	}, nil
}

func (s *Server) calls(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
	return s.st.Calls(store.CallQuery{Limit: qInt(r, "limit"), Before: r.URL.Query().Get("before"),
		Src: qU32(r, "src"), Dst: qU32(r, "dst"), Tag: r.URL.Query().Get("tag"), Text: r.URL.Query().Get("q"), HideRestricted: !isAdmin(u)})
}

func (s *Server) updateCall(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
	id := r.PathValue("id")
	c, ok := s.visibleCall(id, u)
	if !ok {
		return nil, errCode(404, "not found")
	}
	var req struct {
		Tags  *[]string `json:"tags"`
		Notes *string   `json:"notes"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	tags, notes := c.Tags, c.Notes
	if req.Tags != nil {
		tags = []string{}
		seen := map[string]bool{}
		for _, t := range *req.Tags {
			t = strings.TrimSpace(t)
			if t != "" && len(t) <= 40 && !seen[t] && len(tags) < 20 {
				seen[t] = true
				tags = append(tags, t)
			}
		}
	}
	if req.Notes != nil {
		notes = *req.Notes
		if len(notes) > 2000 {
			notes = notes[:2000]
		}
	}
	if err := s.st.UpdateCallMeta(id, tags, notes); err != nil {
		return nil, err
	}
	c, _ = s.st.Call(id)
	s.e.Emit("call_update", c)
	return c, nil
}

func (s *Server) updateSubscriber(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
	id := pathU32(r, "id")
	if id == 0 || id > 0xFFFFFF {
		return nil, errors.New("invalid DMR ID")
	}
	sub, _ := s.st.Subscriber(id)
	var req struct {
		Callsign, Name, Unit, Notes, Vendor *string
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	set := func(dst *string, v *string, max int) {
		if v != nil {
			x := strings.TrimSpace(*v)
			if len(x) > max {
				x = x[:max]
			}
			*dst = x
		}
	}
	set(&sub.Callsign, req.Callsign, 16)
	set(&sub.Name, req.Name, 80)
	set(&sub.Unit, req.Unit, 80)
	set(&sub.Notes, req.Notes, 2000)
	set(&sub.Vendor, req.Vendor, 16)
	sub.ID = id
	if err := s.st.UpdateDirectory(sub); err != nil {
		return nil, err
	}
	sub, _ = s.st.Subscriber(id)
	s.e.Emit("subscriber", sub)
	return sub, nil
}

func (s *Server) putUser(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
	var req struct {
		Username string `json:"username"`
		Role     string `json:"role"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if n := r.PathValue("name"); n != "" {
		req.Username = n
	}
	if req.Username == u.Username && req.Role != "admin" {
		return nil, errors.New("you cannot remove your own admin role")
	}
	// A new password signs that user out; the caller's own session stays.
	keep, _ := s.sessionID(r)
	if err := s.st.PutUserKeep(req.Username, req.Password, req.Role, keep); err != nil {
		return nil, err
	}
	s.st.Audit(u.Username, "user_put", req.Username, req.Role)
	return model.User{Username: req.Username, Role: req.Role}, nil
}

func (s *Server) audioWAV(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	if u == nil || model.RoleRank(u.Role) < model.RoleRank("viewer") {
		writeJSON(w, 401, map[string]string{"error": "login required"})
		return
	}
	c, ok := s.visibleCall(r.PathValue("id"), u)
	if !ok || !c.HasAudio {
		writeJSON(w, 404, map[string]string{"error": "no recording"})
		return
	}
	path, err := s.e.RecordingWAV(c)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if c.Restricted {
		w.Header().Set("Cache-Control", "no-store")
	}
	http.ServeFile(w, r, path)
}

// static serves the SPA with index.html fallback for client routes.
func (s *Server) static() http.Handler {
	files := http.FileServer(http.FS(s.ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(s.ui, p); err != nil {
			// A missing build asset (a page loaded before an update asking for
			// an old chunk) must fail as 404, not load index.html as script.
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			p = "index.html"
			r = r2
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob: https://tile.openstreetmap.org https://*.tile.openstreetmap.org; "+
			"media-src 'self' blob:; connect-src 'self' ws: wss:; style-src 'self' 'unsafe-inline'; script-src 'self' blob:; worker-src 'self' blob:")
		files.ServeHTTP(w, r)
	})
}

// Run serves HTTP (and optionally HTTPS) until ctx ends.
func Run(ctx context.Context, h http.Handler, addr string, log *slog.Logger) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}()
	log.Info("http listening", "addr", addr)
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// nonNil keeps empty results as [] in JSON.
func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
