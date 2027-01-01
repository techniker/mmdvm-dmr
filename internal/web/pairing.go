package web

import (
	"context"
	"errors"
	"net/http"

	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/pair"
)

// hotspotAdder is implemented by nodes that accept hotspots (hub).
type hotspotAdder interface {
	// AddHotspot gives a hotspot a password of its own.
	AddHotspot(id uint32, callsign string) (pair.Reply, pair.Paired, error)
}

// hubPairer is implemented by nodes that connect to a hub (edge).
type hubPairer interface {
	PairWithHub(ctx context.Context, address, code string) (hub string, uplink any, err error)
}

func (s *Server) pairingRoutes() {
	m := s.mux
	if hub, ok := s.node.(hotspotAdder); ok {
		m.HandleFunc("GET /api/pairing", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
			return s.pairing.Status(), nil
		}))
		m.HandleFunc("POST /api/pairing", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
			s.st.Audit(u.Username, "pairing_start", "", "")
			return s.pairing.Start(), nil
		}))
		m.HandleFunc("DELETE /api/pairing", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
			s.pairing.Cancel()
			return nil, nil
		}))
		m.HandleFunc("POST /api/pair", s.api("", func(w http.ResponseWriter, r *http.Request, _ *model.User) (any, error) {
			return s.pairHotspot(hub, r)
		}))
	}
	if edge, ok := s.node.(hubPairer); ok {
		m.HandleFunc("POST /api/uplink/pair", s.api("admin", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
			var req struct{ Address, Code string }
			if err := decode(r, &req); err != nil {
				return nil, err
			}
			name, uplink, err := edge.PairWithHub(r.Context(), req.Address, req.Code)
			if err != nil {
				return nil, err
			}
			s.st.Audit(u.Username, "uplink_pair", req.Address, "")
			s.e.Emit("settings", nil)
			return map[string]any{"hub": name, "uplink": uplink}, nil
		}))
	}
}

// pairHotspot answers a hotspot that sends a pairing code.
func (s *Server) pairHotspot(hub hotspotAdder, r *http.Request) (any, error) {
	var req pair.Request
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	giveBack, ok := s.pairTries.take(clientKey(r))
	if !ok {
		return nil, errCode(429, "too many attempts, try again later")
	}
	var rep pair.Reply
	var paired pair.Paired
	err := s.pairing.Use(req.Code, func() (pair.Paired, error) {
		var err error
		rep, paired, err = hub.AddHotspot(req.ID, req.Callsign)
		return paired, err
	})
	if errors.Is(err, pair.ErrCode) {
		return nil, errCode(403, err.Error())
	}
	giveBack()
	if err != nil {
		return nil, err
	}
	s.st.Audit("hotspot", "paired", paired.Name, clientKey(r))
	s.e.Emit("settings", nil)
	return rep, nil
}

// SetupCode is the code needed to create the first account of a hub, empty if
// none is needed. Only who can read the log of the hub knows it.
func (s *Server) SetupCode() string {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	return s.setupCode
}
