package web

import (
	"net/http"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/store"
)

type bookResponse struct {
	Book        bookItem    `json:"book"`
	Breadcrumbs []crumbItem `json:"breadcrumbs"`
}

func (s *Server) handleBook(w http.ResponseWriter, r *http.Request) {
	uidStr := strings.TrimPrefix(r.URL.Path, "/api/book/")
	uid, err := strconv.ParseUint(strings.TrimSpace(uidStr), 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	set := loadWebSettings(s.st)
	var (
		b      store.Book
		ok     bool
		crumbs []crumbItem
	)
	_ = s.st.View(func(tx *bolt.Tx) error {
		b, ok = store.GetBook(tx, uid)
		if ok && b.Avail == 0 {
			ok = false
		}
		if ok {
			crumbs = s.catalogCrumbs(tx, b.Catalog)
		}
		return nil
	})
	if !ok {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	one := []store.Book{b}
	s.ensureAnnotations(one)
	b = one[0]
	var item bookItem
	_ = s.st.View(func(tx *bolt.Tx) error {
		item = s.makeItem(tx, b, set)
		return nil
	})
	if name, ok := s.sessionUser(r); ok {
		if e, ok := auth.ShelfGet(s.st, name, uid); ok {
			item.OnShelf = true
			item.ReadTime = e.Readtime
		}
	}
	writeJSON(w, http.StatusOK, bookResponse{Book: item, Breadcrumbs: crumbs})
}
