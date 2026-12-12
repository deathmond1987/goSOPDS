package web

import (
	"net/http"
	"strings"
)

func (s *Server) handleAdminRutracker(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Path != "/api/admin/rutracker" {
			writeErr(w, http.StatusNotFound, "unknown endpoint")
			return
		}
		if s.rt == nil {
			writeErr(w, http.StatusServiceUnavailable, "rutracker watcher not started")
			return
		}
		writeJSON(w, http.StatusOK, s.rt.Status())
	case http.MethodPost:
		if s.rt == nil {
			writeErr(w, http.StatusServiceUnavailable, "rutracker watcher not started")
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/check") {
			writeErr(w, http.StatusNotFound, "unknown endpoint")
			return
		}
		err := s.rt.Check(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     err == nil,
			"status": s.rt.Status(),
		})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
