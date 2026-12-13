package web

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/search"
	"gosopds/internal/store"
)

type personItem struct {
	Name      string `json:"name"`
	LangCode  int    `json:"lang_code"`
	BookCount int    `json:"book_count"`
}

type peopleResponse struct {
	Searchtype  string       `json:"searchtype"`
	Searchterms string       `json:"searchterms"`
	Page        int          `json:"page"`
	Limit       int          `json:"limit"`
	Total       int          `json:"total"`
	Pages       int          `json:"pages"`
	Items       []personItem `json:"items"`
}

func (s *Server) handleAuthors(w http.ResponseWriter, r *http.Request) {
	s.peopleHandler(w, r, "authors", "author_books")
}

func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	s.peopleHandler(w, r, "series", "series_books")
}

func (s *Server) peopleHandler(w http.ResponseWriter, r *http.Request, bucket, m2mb string) {
	q := r.URL.Query()
	typ := strings.ToLower(q.Get("searchtype"))
	if typ == "" {
		typ = "m"
	}
	terms := strings.TrimSpace(q.Get("searchterms"))
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	set := loadWebSettings(s.st)
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = set.maxItems
	}
	if limit > set.splitItems {
		limit = set.splitItems
	}
	kind, ok := search.ParseKind(typ)
	if !ok {
		writeErr(w, http.StatusBadRequest, "unknown searchtype (m|b|e)")
		return
	}
	qUp := strings.ToUpper(terms)
	type hit struct {
		name string
		lang int
		st   string
		cnt  int
	}
	var hits []hit
	var total, pages, start, end int
	_ = s.st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte(bucket)).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var name string
			var lang int
			if bucket == "authors" {
				var rec store.AuthorRec
				if json.Unmarshal(v, &rec) != nil {
					continue
				}
				name, lang = rec.Name, rec.LangCode
			} else {
				var rec store.SeriesRec
				if json.Unmarshal(v, &rec) != nil {
					continue
				}
				name, lang = rec.Ser, rec.LangCode
			}
			if name == "" {
				continue
			}
			st := strings.ToUpper(name)
			if qUp != "" && !search.MatchKind(kind, st, qUp) {
				continue
			}
			hits = append(hits, hit{name: name, lang: lang, st: st})
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].st != hits[j].st {
				return hits[i].st < hits[j].st
			}
			return hits[i].name < hits[j].name
		})
		total = len(hits)
		pages = (total + limit - 1) / limit
		if pages > 0 && page > pages {
			page = pages
		}
		start = (page - 1) * limit
		end = start + limit
		if start > total {
			start = total
		}
		if end > total {
			end = total
		}
		for i := start; i < end; i++ {
			hits[i].cnt = search.CountLive(tx, m2mb, hits[i].name)
		}
		return nil
	})
	resp := peopleResponse{
		Searchtype: typ, Searchterms: terms, Page: page, Limit: limit,
		Total: total, Pages: pages, Items: []personItem{},
	}
	for _, h := range hits[start:end] {
		resp.Items = append(resp.Items, personItem{Name: h.name, LangCode: h.lang, BookCount: h.cnt})
	}
	writeJSON(w, http.StatusOK, resp)
}
