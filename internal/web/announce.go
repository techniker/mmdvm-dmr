package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/audio"
	"sixtopia.net/mmdvm-dmr/internal/model"
)

// SetAnnouncer enables the announcement endpoints.
func (s *Server) SetAnnouncer(a *announce.Service) {
	s.ann = a
	m := s.mux
	m.HandleFunc("GET /api/announce", s.api("viewer", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		return map[string]any{"voices": a.Voices(), "files": a.Files(), "vocoder": s.e.Vocoder().Available(), "active": a.Active(), "schedule": a.Schedule()}, nil
	}))
	m.HandleFunc("POST /api/announce/files", s.upload)
	m.HandleFunc("GET /api/announce/files/{id}/audio.wav", func(w http.ResponseWriter, r *http.Request) {
		if u := s.user(r); u == nil || model.RoleRank(u.Role) < model.RoleRank("viewer") {
			writeJSON(w, 401, map[string]string{"error": "login required"})
			return
		}
		p, err := a.WAVPath(r.PathValue("id"))
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, p)
	})
	m.HandleFunc("DELETE /api/announce/files/{id}", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		s.st.Audit(u.Username, "announcement_delete", r.PathValue("id"), "")
		return nil, a.Delete(r.PathValue("id"))
	}))
	m.HandleFunc("POST /api/announce/play", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req announce.PlayRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p, err := a.Play(req, u.Username)
		if err != nil {
			return nil, err
		}
		return p, nil
	}))
	m.HandleFunc("POST /api/announce/trigger", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			What string `json:"what"` // id | clock | event
			ID   string `json:"id"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p, err := a.Trigger(req.What, req.ID, u.Username)
		if err != nil {
			return nil, errCode(400, err.Error())
		}
		return p, nil
	}))
	m.HandleFunc("POST /api/announce/stop", s.api("dispatcher", func(w http.ResponseWriter, r *http.Request, u *model.User) (any, error) {
		var req struct {
			ID string `json:"id"` // empty = stop all
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		s.st.Audit(u.Username, "announcement_stop", req.ID, "")
		return nil, a.Stop(req.ID)
	}))
	m.HandleFunc("POST /api/announce/preview", func(w http.ResponseWriter, r *http.Request) {
		u := s.user(r)
		if u == nil || model.RoleRank(u.Role) < model.RoleRank("dispatcher") {
			writeJSON(w, 401, map[string]string{"error": "dispatcher role required"})
			return
		}
		var req struct{ Text, Voice string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		pcm, err := a.Speak(ctx, req.Text, req.Voice)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(audio.EncodeWAV(pcm))
	})
}

// upload accepts a WAV body (the browser converts other formats) up to 40 MB.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	u := s.user(r)
	if u == nil || model.RoleRank(u.Role) < model.RoleRank("dispatcher") {
		writeJSON(w, 401, map[string]string{"error": "dispatcher role required"})
		return
	}
	if !sameOrigin(r) {
		writeJSON(w, 403, map[string]string{"error": "cross-origin request refused"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 40<<20))
	if err != nil {
		writeJSON(w, 413, map[string]string{"error": "file too large (max 40 MB)"})
		return
	}
	f, err := s.ann.Upload(r.URL.Query().Get("name"), body)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	s.st.Audit(u.Username, "announcement_upload", f.ID, f.Name)
	writeJSON(w, 200, f)
}
