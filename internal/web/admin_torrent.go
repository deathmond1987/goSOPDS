package web

import (
	"context"
	"net/http"
	"strings"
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
			// Без дедлайна: закачка раздачи длится часами, а обрыв по часам
			// рвал бы уже скачанное и выкидывал карточку в «остановлено».
			syncCtx, cancel := context.WithCancel(s.ctx)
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
