package web

import (
	"embed"
	"net/http"
)

//go:embed static/images/favicon.ico
var staticFS embed.FS

func (s *Server) registerStatic(mux *http.ServeMux) {
	mux.HandleFunc("/static/images/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		data, err := staticFS.ReadFile("static/images/favicon.ico")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=604800")
		_, _ = w.Write(data)
	})
}
