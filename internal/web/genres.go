package web

import (
	"encoding/json"
	"net/http"
	"sort"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/search"
	"gosopds/internal/store"
)

type genreItem struct {
	Section    string `json:"section,omitempty"`
	Genre      string `json:"genre,omitempty"`
	Subsection string `json:"subsection,omitempty"`
	BookCount  int    `json:"book_count"`
}

type genresResponse struct {
	Section string      `json:"section"`
	Total   int         `json:"total"`
	Items   []genreItem `json:"items"`
}

type genreRow struct {
	slug string
	rec  store.GenreRec
	cnt  int
}

func (s *Server) handleGenres(w http.ResponseWriter, r *http.Request) {
	section := r.URL.Query().Get("section")
	var items []genreItem
	var rows []genreRow
	_ = s.st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("genres")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var rec store.GenreRec
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			slug := string(k)
			if rec.Genre == "" {
				rec.Genre = slug
			}
			if section != "" && rec.Section != section {
				continue
			}
			rows = append(rows, genreRow{slug: slug, rec: rec, cnt: search.CountLive(tx, "genre_books", slug)})
		}
		return nil
	})
	if section == "" {
		counts := map[string]int{}
		for _, g := range rows {
			if g.rec.Section == "" {
				continue
			}
			counts[g.rec.Section] += g.cnt
		}
		for sec, cnt := range counts {
			if cnt > 0 {
				items = append(items, genreItem{Section: sec, BookCount: cnt})
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Section < items[j].Section })
	} else {
		for _, g := range rows {
			if g.rec.Section != section || g.cnt == 0 {
				continue
			}
			sub := g.rec.Subsection
			if sub == "" {
				sub = g.slug
			}
			items = append(items, genreItem{Genre: g.slug, Subsection: sub, BookCount: g.cnt})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Subsection < items[j].Subsection })
	}
	if items == nil {
		items = []genreItem{}
	}
	writeJSON(w, http.StatusOK, genresResponse{Section: section, Total: len(items), Items: items})
}
