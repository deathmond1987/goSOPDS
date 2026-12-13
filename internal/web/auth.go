package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
)

func (s *Server) sessionUser(r *http.Request) (string, bool) {
	c, err := r.Cookie(auth.CookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return auth.SessionUser(s.st, c.Value)
}

func (s *Server) sessionUserRec(r *http.Request) (string, bool, bool) {
	name, ok := s.sessionUser(r)
	if !ok {
		return "", false, false
	}
	isAdmin := false
	_ = s.st.View(func(tx *bolt.Tx) error {
		u, found := auth.GetStoredUser(tx, name)
		isAdmin = found && u.IsAdmin && u.IsActive
		return nil
	})
	return name, isAdmin, true
}

// adminGate требует активную админ-сессию всегда, даже при GOSOPDS_AUTH=off —
// намеренно: admin-API не открывается вместе с публичным OPDS.
func (s *Server) adminGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, isAdmin, ok := s.sessionUserRec(r)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if !isAdmin {
			writeErr(w, http.StatusForbidden, "admin access required")
			return
		}
		next(w, r)
	}
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ip := clientIP(r)
	if s.loginLimiter.blocked(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts")
		return
	}
	var req loginReq
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, ok := auth.Authenticate(s.st, strings.TrimSpace(req.Username), req.Password)
	if !ok {
		s.loginLimiter.fail(ip)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	s.loginLimiter.reset(ip)
	token, err := auth.CreateSession(s.st, u.Username)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}
	setSessionCookie(w, r, token, auth.SessionTTL)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "username": u.Username, "is_admin": u.IsAdmin,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
		auth.DeleteSession(s.st, c.Value)
	}
	setSessionCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	name, isAdmin, ok := s.sessionUserRec(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false, "username": "", "is_admin": false,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true, "username": name, "is_admin": isAdmin,
	})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	c := &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
	if ttl > 0 {
		c.MaxAge = int(ttl.Seconds())
		c.Expires = time.Now().Add(ttl)
	} else {
		c.MaxAge = -1
		c.Expires = time.Unix(0, 0)
	}
	http.SetCookie(w, c)
}

func (s *Server) requireSession(w http.ResponseWriter, r *http.Request) (string, bool) {
	name, ok := s.sessionUser(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return "", false
	}
	return name, true
}

type shelfAddReq struct {
	UID uint64 `json:"uid"`
}

func (s *Server) handleShelves(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		name, ok := s.requireSession(w, r)
		if !ok {
			return
		}
		items := auth.ShelfList(s.st, name)
		if items == nil {
			items = []auth.ShelfEntry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		name, ok := s.requireSession(w, r)
		if !ok {
			return
		}
		var req shelfAddReq
		if err := decodeJSONBody(w, r, &req); err != nil || req.UID == 0 {
			writeErr(w, http.StatusBadRequest, "invalid uid")
			return
		}
		if err := auth.AddToShelf(s.st, name, req.UID); err != nil {
			writeErr(w, http.StatusInternalServerError, "store error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": req.UID})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleShelvesClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	removed, err := auth.ClearShelf(s.st, name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

func (s *Server) handleShelvesSub(w http.ResponseWriter, r *http.Request) {
	tail := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/shelves/"), "/")
	if tail == "clear" {
		s.handleShelvesClear(w, r)
		return
	}
	s.handleShelvesItem(w, r)
}

func (s *Server) handleShelvesItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	uidStr := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/shelves/"), "/")
	uid, err := strconv.ParseUint(uidStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid uid")
		return
	}
	if err := auth.RemoveFromShelf(s.st, name, uid); err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": uid})
}
