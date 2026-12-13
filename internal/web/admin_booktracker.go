package web

import (
	"net/http"
	"strings"
)

func (s *Server) handleAdminBooktracker(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Path != "/api/admin/booktracker" {
			writeErr(w, http.StatusNotFound, "unknown endpoint")
			return
		}
		if s.bt == nil {
			writeErr(w, http.StatusServiceUnavailable, "booktracker watcher not started")
			return
		}
		writeJSON(w, http.StatusOK, s.bt.Status())
	case http.MethodPost:
		if s.bt == nil {
			writeErr(w, http.StatusServiceUnavailable, "booktracker watcher not started")
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/check"):
			err := s.bt.Check(r.Context())
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     err == nil,
				"status": s.bt.Status(),
			})
		case strings.HasSuffix(r.URL.Path, "/apply"):
			err := s.bt.ApplyPending(r.Context())
			resp := map[string]any{"ok": err == nil, "status": s.bt.Status()}
			if err != nil {
				resp["error"] = err.Error()
			}
			writeJSON(w, http.StatusOK, resp)
		default:
			writeErr(w, http.StatusNotFound, "unknown endpoint")
		}
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
