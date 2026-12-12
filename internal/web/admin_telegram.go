package web

import (
	"net/http"

	"gosopds/internal/bot"
)

func (s *Server) handleAdminTelegramTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, bot.CheckConnection(r.Context(), s.st, s.cfg))
}
