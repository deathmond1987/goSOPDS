package web

import (
	"net/http"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/opds"
	"gosopds/internal/search"
)

type facetsResponse struct {
	Kind       string              `json:"kind"`
	Lang       int                 `json:"lang"`
	Chars      string              `json:"chars"`
	Total      int                 `json:"total"`
	SplitItems int                 `json:"splititems"`
	Groups     []search.FacetGroup `json:"groups"`
}

func (s *Server) handleFacets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind == "" {
		kind = "books"
	}
	if kind != "books" && kind != "authors" && kind != "series" {
		writeErr(w, http.StatusBadRequest, "unknown kind (books|authors|series)")
		return
	}
	lang, _ := strconv.Atoi(q.Get("lang"))
	chars := q.Get("chars")
	var groups []search.FacetGroup
	err := s.st.View(func(tx *bolt.Tx) error {
		switch kind {
		case "books":
			gs, err := search.FacetGroups(tx, lang, chars)
			if err != nil {
				return err
			}
			groups = gs
		case "authors":
			groups = opds.AuthorFacetGroups(tx, lang, chars)
		case "series":
			groups = opds.SeriesFacetGroups(tx, lang, chars)
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	if groups == nil {
		groups = []search.FacetGroup{}
	}
	writeJSON(w, http.StatusOK, facetsResponse{
		Kind: kind, Lang: lang, Chars: chars, Total: len(groups),
		SplitItems: loadWebSettings(s.st).splitItems, Groups: groups,
	})
}
