package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/search"
	"gosopds/internal/store"
)

var errEmptyTitle = errors.New("empty title")

type adminBookItem struct {
	UID        uint64   `json:"uid"`
	Title      string   `json:"title"`
	Authors    []string `json:"authors,omitempty"`
	Catalog    string   `json:"catalog"`
	Path       string   `json:"path"`
	Filename   string   `json:"filename"`
	Ext        string   `json:"ext"`
	Filesize   int64    `json:"filesize"`
	LangCode   int      `json:"lang_code"`
	Docdate    string   `json:"docdate"`
	Avail      int      `json:"avail"`
	Annotation string   `json:"annotation,omitempty"`
}

func adminItem(b store.Book) adminBookItem {
	return adminBookItem{
		UID: b.UID, Title: b.Title, Authors: b.Authors,
		Catalog: b.Catalog, Path: b.Path, Filename: b.Filename,
		Ext: b.Ext, Filesize: b.Filesize, LangCode: b.LangCode,
		Docdate: b.Docdate, Avail: b.Avail, Annotation: b.Annotation,
	}
}

func (s *Server) handleAdminBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	typ := strings.ToLower(q.Get("searchtype"))
	if typ == "" {
		typ = "all"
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
	var books []store.Book
	err := s.st.View(func(tx *bolt.Tx) error {
		var err error
		switch typ {
		case "all":
			c := tx.Bucket([]byte("books")).Cursor()
			for k, v := c.First(); k != nil; k, v = c.Next() {
				var b store.Book
				if json.Unmarshal(v, &b) != nil {
					continue
				}
				books = append(books, b)
			}
		case "m", "b":
			kind := search.KindContains
			if typ == "b" {
				kind = search.KindPrefix
			}
			books, err = search.SearchBooks(tx, kind, terms)
		case "a":
			books, err = search.SearchBooksByAuthor(tx, terms)
		case "s":
			books, err = search.SearchBooksBySeries(tx, terms)
		case "g":
			books, err = search.SearchBooksByGenre(tx, terms)
		default:
			err = errBadSearchtype
		}
		return err
	})
	if err != nil {
		msg := err.Error()
		if errors.Is(err, errBadSearchtype) {
			msg = "unknown searchtype (all|m|b|a|s|g)"
		}
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	total := len(books)
	pages := (total + limit - 1) / limit
	if pages > 0 && page > pages {
		page = pages
	}
	start := (page - 1) * limit
	end := start + limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	items := make([]adminBookItem, 0, end-start)
	for _, b := range books[start:end] {
		items = append(items, adminItem(b))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"searchtype": typ, "searchterms": terms, "page": page,
		"limit": limit, "total": total, "pages": pages, "items": items,
	})
}

type adminBookUpdateReq struct {
	Title      *string `json:"title,omitempty"`
	Annotation *string `json:"annotation,omitempty"`
	Docdate    *string `json:"docdate,omitempty"`
	Avail      *int    `json:"avail,omitempty"`
}

func (s *Server) handleAdminBook(w http.ResponseWriter, r *http.Request) {
	uidStr := strings.TrimPrefix(r.URL.Path, "/api/admin/book/")
	uid, err := strconv.ParseUint(strings.TrimSpace(uidStr), 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.adminBookGet(w, uid)
	case http.MethodPut:
		s.adminBookUpdate(w, r, uid)
	case http.MethodDelete:
		s.adminBookDelete(w, uid)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) adminBookGet(w http.ResponseWriter, uid uint64) {
	var (
		b  store.Book
		ok bool
	)
	_ = s.st.View(func(tx *bolt.Tx) error {
		b, ok = store.GetBook(tx, uid)
		return nil
	})
	if !ok {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"book": adminItem(b)})
}

func adjustAllBooks(tx *bolt.Tx, delta int) {
	c, ok := store.GetCounter(tx, "allbooks")
	if !ok {
		return
	}
	n := c.Value + int64(delta)
	if n < 0 {
		n = 0
	}
	_ = store.PutCounter(tx, "allbooks", n)
}

func (s *Server) adminBookUpdate(w http.ResponseWriter, r *http.Request, uid uint64) {
	var req adminBookUpdateReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Avail != nil && *req.Avail != 0 && *req.Avail != 1 && *req.Avail != 2 {
		writeErr(w, http.StatusBadRequest, "avail must be 0, 1 or 2")
		return
	}
	var (
		out      adminBookItem
		notFound bool
		retitle  bool
	)
	err := s.st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, uid)
		if !ok {
			notFound = true
			return nil
		}
		if req.Title != nil {
			newTitle := strings.TrimSpace(*req.Title)
			if newTitle == "" {
				return errEmptyTitle
			}
			if newTitle != b.Title {
				if err := search.UnindexBook(tx, uid, b.Title); err != nil {
					return err
				}
				b.Title = newTitle
				retitle = true
			}
		}
		if req.Annotation != nil {
			b.Annotation = *req.Annotation
			b.Annotated = strings.TrimSpace(*req.Annotation) != ""
		}
		if req.Docdate != nil {
			b.Docdate = strings.TrimSpace(*req.Docdate)
		}
		if req.Avail != nil && *req.Avail != b.Avail {
			newAvail := *req.Avail
			if b.Avail != 0 && newAvail == 0 {
				adjustAllBooks(tx, -1)
			} else if b.Avail == 0 && newAvail != 0 {
				adjustAllBooks(tx, +1)
			}
			b.Avail = newAvail
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		if retitle {
			if err := search.IndexBook(tx, uid, b.Title, b.Docdate, b.Avail); err != nil {
				return err
			}
		} else {
			if err := search.UpdateBookIndex(tx, b); err != nil {
				return err
			}
		}
		out = adminItem(b)
		return nil
	})
	if err != nil {
		if errors.Is(err, errEmptyTitle) {
			writeErr(w, http.StatusBadRequest, "title must not be empty")
			return
		}
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	if notFound {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "book": out})
}

func (s *Server) adminBookDelete(w http.ResponseWriter, uid uint64) {
	var notFound bool
	err := s.st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, uid)
		if !ok {
			notFound = true
			return nil
		}
		if b.Avail == 0 {
			return nil
		}
		b.Avail = 0
		adjustAllBooks(tx, -1)
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return search.UpdateBookIndex(tx, b)
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	if notFound {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true})
}
