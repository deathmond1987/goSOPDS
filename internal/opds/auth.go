package opds

import (
	"net/http"

	"gosopds/internal/auth"
)

const authRealm = `Basic realm="OPDS"`

func (s *Server) authGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.AuthEnabled(s.st) {
			next(w, r)
			return
		}
		if _, ok := auth.UserFromRequest(s.st, r); !ok {
			w.Header().Set("WWW-Authenticate", authRealm)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte("<html><title>Auth required</title><body><h1>Authorization Required</h1></body></html>"))
			return
		}
		next(w, r)
	}
}

func (s *Server) noteShelf(r *http.Request, uid uint64) {
	if !auth.AuthEnabled(s.st) {
		return
	}
	user, ok := auth.UserFromRequest(s.st, r)
	if !ok {
		return
	}
	_ = auth.AddToShelf(s.st, user, uid)
}
