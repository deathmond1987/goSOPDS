package opds

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/converter"
	"gosopds/internal/covers"
	"gosopds/internal/store"
	"gosopds/internal/version"

	"gosopds/internal/config"
)

type feedSettings struct {
	title       string
	subtitle    string
	icon        string
	maxItems    int
	splitItems  int
	doublesHide bool
}

func defaultSettings() feedSettings {
	return feedSettings{
		title:       "HomeLib",
		subtitle:    fmt.Sprintf("Домашняя библиотека Version %s.", version.Value),
		icon:        "/static/images/favicon.ico",
		maxItems:    60,
		splitItems:  300,
		doublesHide: true,
	}
}

func loadSettings(st *store.Store) feedSettings {
	s := defaultSettings()
	vals := settingValues(st, "GOSOPDS_TITLE", "GOSOPDS_SUBTITLE", "GOSOPDS_ICON",
		"GOSOPDS_MAXITEMS", "GOSOPDS_SPLITITEMS", "GOSOPDS_DOUBLES_HIDE")
	str := func(key string, dst *string) {
		if v, ok := vals[key]; ok && v != "" {
			*dst = v
		}
	}
	num := func(key string, dst *int) {
		if v, ok := vals[key]; ok && v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				*dst = n
			}
		}
	}
	boolean := func(key string, dst *bool) {
		if v, ok := vals[key]; ok && v != "" {
			*dst = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
		}
	}
	str("GOSOPDS_TITLE", &s.title)
	str("GOSOPDS_SUBTITLE", &s.subtitle)
	str("GOSOPDS_ICON", &s.icon)
	num("GOSOPDS_MAXITEMS", &s.maxItems)
	num("GOSOPDS_SPLITITEMS", &s.splitItems)
	boolean("GOSOPDS_DOUBLES_HIDE", &s.doublesHide)
	return s
}

func settingValues(st *store.Store, keys ...string) map[string]string {
	out := make(map[string]string, len(keys))
	st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		if b == nil {
			return nil
		}
		for _, key := range keys {
			v := b.Get([]byte(key))
			if v == nil {
				continue
			}
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				out[key] = rec.Value
			} else {
				out[key] = string(v)
			}
		}
		return nil
	})
	return out
}

type Server struct {
	st      *store.Store
	cv      *covers.Cache
	cfg     config.Config
	conv    converter.Converter
	convSem chan struct{}
}

func NewServer(st *store.Store, cv *covers.Cache, cfg config.Config) *Server {
	return &Server{st: st, cv: cv, cfg: cfg, conv: converter.New(nil), convSem: make(chan struct{}, maxConcurrentConverts)}
}

func (s *Server) SetConverterLog(log *slog.Logger) {
	if log != nil {
		s.conv = converter.New(log)
	}
}

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("/.well-known/opds", s.wellKnown)
	mux.HandleFunc("/opds", s.legacyRedirect)
	mux.HandleFunc("/opds/view_html/", s.authGate(s.handleViewHTML))
	mux.HandleFunc("/opds/", s.authGate(s.handle))
	mux.HandleFunc("/thumb", s.thumbHandler)
	mux.HandleFunc("/thumb/", s.thumbHandler)
	mux.HandleFunc("/cover", s.coverHandler)
	mux.HandleFunc("/cover/", s.coverHandler)
}

func (s *Server) Handler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case strings.HasPrefix(p, "/opds/view_html/"):
			s.authGate(s.handleViewHTML)(w, r)
		case strings.HasPrefix(p, "/opds/"):
			s.authGate(s.handle)(w, r)
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

func (s *Server) legacyRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/opds/v2/", http.StatusMovedPermanently)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	p := r.URL.EscapedPath()
	rest := strings.TrimPrefix(p, "/opds/")
	if rest == "" {
		http.Redirect(w, r, "/opds/v2/", http.StatusMovedPermanently)
		return
	}
	var raw []string
	for _, x := range strings.Split(rest, "/") {
		if x == "" {
			continue
		}
		raw = append(raw, x)
	}
	if len(raw) == 0 || raw[0] != "v2" {
		http.Redirect(w, r, "/opds/v2/"+rest, http.StatusMovedPermanently)
		return
	}
	segs := make([]string, 0, len(raw))
	for _, x := range raw[1:] {
		d, err := url.PathUnescape(x)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		segs = append(segs, strings.ReplaceAll(d, "+", " "))
	}
	s.route(w, r, segs)
}

func (s *Server) route(w http.ResponseWriter, r *http.Request, segs []string) {
	if len(segs) == 0 {
		s.mainFeed(w, r)
		return
	}
	switch segs[0] {
	case "catalogs":
		switch len(segs) {
		case 1:
			s.catalogsFeed(w, r, "", 1)
		case 2:
			s.catalogsFeed(w, r, segs[1], 1)
		case 3:
			page, err := strconv.Atoi(segs[2])
			if err != nil || page < 1 {
				http.NotFound(w, r)
				return
			}
			s.catalogsFeed(w, r, segs[1], page)
		default:
			http.NotFound(w, r)
		}
	case "books", "authors", "series":
		s.facetRoot(w, r, segs[0], segs[1:])
	case "genres":
		switch len(segs) {
		case 1:
			s.genresSections(w, r)
		case 2:
			s.genresSubsections(w, r, segs[1])
		default:
			http.NotFound(w, r)
		}
	case "search":
		s.searchRoot(w, r, segs[1:])
	case "thumb", "cover":
		if len(segs) != 2 {
			http.NotFound(w, r)
			return
		}
		uid, err := strconv.ParseUint(segs[1], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if segs[0] == "thumb" {
			s.serveThumb(w, r, uid)
		} else {
			s.serveCover(w, r, uid)
		}
	case "download":
		if len(segs) != 3 {
			http.NotFound(w, r)
			return
		}
		uid, err := strconv.ParseUint(segs[1], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if segs[2] != "0" && segs[2] != "1" {
			http.NotFound(w, r)
			return
		}
		s.downloadHandler(w, r, uid, segs[2])
	case "convert":
		if len(segs) != 3 {
			http.NotFound(w, r)
			return
		}
		uid, err := strconv.ParseUint(segs[1], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		s.convertHandler(w, r, uid, segs[2])
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) facetRoot(w http.ResponseWriter, r *http.Request, kind string, segs []string) {
	switch len(segs) {
	case 0:
		s.langFeed(w, r, kind)
	case 1:
		lang, err := strconv.Atoi(segs[0])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		s.facetFeed(w, r, kind, lang, "")
	case 2:
		lang, err := strconv.Atoi(segs[0])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		s.facetFeed(w, r, kind, lang, segs[1])
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) searchRoot(w http.ResponseWriter, r *http.Request, segs []string) {
	if len(segs) == 0 {
		http.NotFound(w, r)
		return
	}
	if len(segs) == 1 {
		s.searchTypesFeed(w, r, segs[0])
		return
	}
	if len(segs) < 3 || len(segs) > 4 {
		http.NotFound(w, r)
		return
	}
	kind, typ, terms := segs[0], segs[1], segs[2]
	page := 1
	if len(segs) == 4 {
		var err error
		page, err = strconv.Atoi(segs[3])
		if err != nil || page < 1 {
			http.NotFound(w, r)
			return
		}
	}
	switch kind {
	case "books":
		if !validSearchType(typ, "mbesag") {
			http.NotFound(w, r)
			return
		}
		s.searchBooksFeed(w, r, typ, terms, page)
	case "authors":
		if !validSearchType(typ, "bme") {
			http.NotFound(w, r)
			return
		}
		s.searchAuthorsFeed(w, r, typ, terms, page)
	case "series":
		if !validSearchType(typ, "bmea") {
			http.NotFound(w, r)
			return
		}
		s.searchSeriesFeed(w, r, typ, terms, page)
	default:
		http.NotFound(w, r)
	}
}

func validSearchType(typ, allowed string) bool {
	return len(typ) == 1 && strings.ContainsRune(allowed, rune(typ[0]))
}

func (s *Server) renderFeed(w http.ResponseWriter, f Feed) {
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	w.Write(f.Render())
}

func (s *Server) settings() feedSettings {
	return loadSettings(s.st)
}

func (s *Server) nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) feedBase(r *http.Request, selfPath string) Feed {
	cfg := s.settings()
	return Feed{
		ID:       absURL(r, selfPath),
		Title:    cfg.title,
		Subtitle: cfg.subtitle,
		Icon:     cfg.icon,
		Self:     selfPath,
		Start:    "/opds/v2/",
		Updated:  s.nowRFC3339(),
	}
}

func absURL(r *http.Request, p string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + p
}

func escSeg(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (s *Server) wellKnown(w http.ResponseWriter, r *http.Request) {
	cfg := s.settings()
	links := []map[string]any{
		{"rel": "self", "href": absURL(r, "/.well-known/opds"), "type": "application/opds+json"},
		{"rel": "start", "href": "/opds/v2/", "type": navLinkType},
		{"rel": "search", "href": "/opds/v2/search/{searchTerms}/", "type": navLinkType, "template": true},
	}
	nav := []struct{ rel, title, href string }{
		{"subsection", cfg.title + " | " + strByCatalogs, "/opds/v2/catalogs/"},
		{"subsection", cfg.title + " | " + strByAuthors, "/opds/v2/authors/"},
		{"subsection", cfg.title + " | " + strByTitles, "/opds/v2/books/"},
		{"subsection", cfg.title + " | " + strByGenres, "/opds/v2/genres/"},
		{"subsection", cfg.title + " | " + strBySeries, "/opds/v2/series/"},
	}
	for _, n := range nav {
		links = append(links, map[string]any{"rel": n.rel, "href": n.href, "type": navLinkType, "title": n.title})
	}
	doc := map[string]any{
		"metadata": map[string]any{
			"title":    cfg.title,
			"subtitle": cfg.subtitle,
		},
		"links": links,
	}
	w.Header().Set("Content-Type", "application/opds+json; charset=utf-8")
	json.NewEncoder(w).Encode(doc)
}

func (s *Server) thumbHandler(w http.ResponseWriter, r *http.Request) {
	uid, err := uidFromPath(r.URL.Path, "/thumb")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveThumb(w, r, uid)
}

func (s *Server) coverHandler(w http.ResponseWriter, r *http.Request) {
	uid, err := uidFromPath(r.URL.Path, "/cover")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveCover(w, r, uid)
}

func uidFromPath(p, prefix string) (uint64, error) {
	s := strings.TrimPrefix(p, prefix)
	s = strings.Trim(s, "/")
	if s == "" {
		return 0, errors.New("empty uid")
	}
	return strconv.ParseUint(s, 10, 64)
}

func (s *Server) serveThumb(w http.ResponseWriter, r *http.Request, uid uint64) {
	res, err := s.cv.Thumbnail(r.Context(), uid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if res.NoCover {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(res.Thumb)
}

func (s *Server) serveCover(w http.ResponseWriter, r *http.Request, uid uint64) {
	res, err := s.cv.FullCover(r.Context(), uid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Type", res.OrigMime)
	w.Write(res.Orig)
}
