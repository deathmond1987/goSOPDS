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
		if !strings.HasSuffix(r.URL.Path, "/check") {
			writeErr(w, http.StatusNotFound, "unknown endpoint")
			return
		}
		err := s.bt.Check(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     err == nil,
			"status": s.bt.Status(),
		})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
