package web

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"gosopds/internal/booktracker"
	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/store"
	"gosopds/internal/torrent"
)

type Server struct {
	st           *store.Store
	cv           *covers.Cache
	cfg          config.Config
	ctx          context.Context
	tr           *torrent.Engine
	bt           *booktracker.Watcher
	loginLimiter *attemptLimiter
}

func NewServer(st *store.Store, cv *covers.Cache, cfg config.Config) *Server {
	return &Server{st: st, cv: cv, cfg: cfg, ctx: context.Background(), loginLimiter: newAttemptLimiter(10, 15*time.Minute)}
}

func (s *Server) SetTorrentEngine(e *torrent.Engine) { s.tr = e }

func (s *Server) SetBooktrackerWatcher(w *booktracker.Watcher) { s.bt = w }

func (s *Server) SetBaseContext(ctx context.Context) { s.ctx = ctx }

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/info", requireGET(s.handleInfo))
	mux.HandleFunc("/api/books", requireGET(s.handleBooks))
	mux.HandleFunc("/api/authors", requireGET(s.handleAuthors))
	mux.HandleFunc("/api/series", requireGET(s.handleSeries))
	mux.HandleFunc("/api/genres", requireGET(s.handleGenres))
	mux.HandleFunc("/api/catalog", requireGET(s.handleCatalog))
	mux.HandleFunc("/api/book/", requireGET(s.handleBook))
	mux.HandleFunc("/api/facets", requireGET(s.handleFacets))
	mux.HandleFunc("/api/login", s.handleLogin)
	mux.HandleFunc("/api/logout", s.handleLogout)
	mux.HandleFunc("/api/session", requireGET(s.handleSession))
	mux.HandleFunc("/api/shelves", s.handleShelves)
	mux.HandleFunc("/api/shelves/", s.handleShelvesSub)
	mux.HandleFunc("/api/admin/settings", s.adminGate(s.handleAdminSettings))
	mux.HandleFunc("/api/admin/books", s.adminGate(s.handleAdminBooks))
	mux.HandleFunc("/api/admin/book/", s.adminGate(s.handleAdminBook))
	mux.HandleFunc("/api/admin/catalog", s.adminGate(s.handleAdminCatalog))
	mux.HandleFunc("/api/admin/users", s.adminGate(s.handleAdminUsers))
	mux.HandleFunc("/api/admin/users/", s.adminGate(s.handleAdminUsersItem))
	mux.HandleFunc("/api/admin/torrent", s.adminGate(s.handleAdminTorrent))
	mux.HandleFunc("/api/admin/torrent/", s.adminGate(s.handleAdminTorrent))
	mux.HandleFunc("/api/admin/booktracker", s.adminGate(s.handleAdminBooktracker))
	mux.HandleFunc("/api/admin/booktracker/", s.adminGate(s.handleAdminBooktracker))
	mux.HandleFunc("/api/admin/telegram/test", s.adminGate(s.handleAdminTelegramTest))
	mux.HandleFunc("/api/", s.handleAPIUnknown)
	s.registerStatic(mux)
	s.registerSPA(mux)
}

func requireGET(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAPIUnknown(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotFound, "unknown endpoint")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

const maxJSONBody = 1 << 20

func decodeJSONBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	return json.NewDecoder(r.Body).Decode(v)
}
