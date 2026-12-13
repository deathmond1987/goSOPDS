package web

import (
	"context"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleAdminTorrent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Path != "/api/admin/torrent" {
			writeErr(w, http.StatusNotFound, "unknown endpoint")
			return
		}
		if s.tr == nil {
			writeErr(w, http.StatusServiceUnavailable, "torrent engine not started")
			return
		}
		writeJSON(w, http.StatusOK, s.tr.Status())
	case http.MethodPost:
		if s.tr == nil {
			writeErr(w, http.StatusServiceUnavailable, "torrent engine not started")
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/sync"):
			syncCtx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
			go func() {
				defer cancel()
				_ = s.tr.SyncNow(syncCtx)
			}()
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true})
		case strings.HasSuffix(r.URL.Path, "/stop"):
			stopped := s.tr.Stop()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
		default:
			writeErr(w, http.StatusNotFound, "unknown endpoint")
		}
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
