package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

var errBadSearchtype = errors.New("unknown searchtype")

func (s *Server) handleBooks(w http.ResponseWriter, r *http.Request) {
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
	var shelfUIDs []uint64
	readTimes := map[uint64]string{}
	if typ == "u" {
		if name, ok := s.sessionUser(r); ok {
			for _, e := range auth.ShelfList(s.st, name) {
				shelfUIDs = append(shelfUIDs, e.UID)
				readTimes[e.UID] = e.Readtime
			}
		} else if auth.AuthEnabled(s.st) {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var books []store.Book
	var total int
	err := s.st.View(func(tx *bolt.Tx) error {
		var err error
		switch typ {
		case "m", "b":
			kind := search.KindContains
			if typ == "b" {
				kind = search.KindPrefix
			}
			var pb []store.Book
			var tp, cp int
			pb, tp, cp, err = search.SearchBooksPage(tx, kind, terms, page, limit)
			books, total, page = pb, tp, cp
		case "a":
			var pb []store.Book
			var tp, cp int
			pb, tp, cp, err = search.SearchAuthorPage(tx, terms, page, limit)
			books, total, page = pb, tp, cp
		case "s":
			var pb []store.Book
			var tp, cp int
			pb, tp, cp, err = search.SearchSeriesPage(tx, terms, page, limit)
			books, total, page = pb, tp, cp
		case "g":
			var pb []store.Book
			var tp, cp int
			pb, tp, cp, err = search.SearchGenrePage(tx, terms, page, limit)
			books, total, page = pb, tp, cp
		case "d":
			books, err = duplicateBooks(tx, terms)
		case "i":
			books, err = bookByID(tx, terms)
		case "u":
			books = shelfBooks(tx, shelfUIDs)
		default:
			err = errBadSearchtype
		}
		return err
	})
	if err != nil {
		if errors.Is(err, errBadSearchtype) {
			err = fmt.Errorf("unknown searchtype (m|b|a|s|g|d|i|u)")
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var list []store.Book
	for _, b := range books {
		if b.Avail != 0 || typ == "i" {
			list = append(list, b)
		}
	}
	doubles := map[uint64]int{}
	if set.doublesHide && typ != "d" && typ != "u" {
		list, doubles = dedupeConsecutive(list)
	}
	var pageBooks []store.Book
	switch typ {
	case "m", "b", "a", "s", "g":
		pageBooks = list
	default:
		total = len(list)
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
		if start < end {
			pageBooks = list[start:end]
		}
	}
	pages := (total + limit - 1) / limit
	resp := booksResponse{
		Searchtype: typ, Searchterms: terms, Page: page, Limit: limit,
		Total: total, Pages: pages, Items: []bookItem{},
	}
	_ = s.st.View(func(tx *bolt.Tx) error {
		for _, b := range pageBooks {
			it := s.makeItem(tx, b, set)
			it.Doubles = doubles[b.UID]
			if typ == "u" {
				it.OnShelf = true
			}
			if rt, ok := readTimes[b.UID]; ok {
				it.ReadTime = rt
			}
			resp.Items = append(resp.Items, it)
		}
		return nil
	})
	writeJSON(w, http.StatusOK, resp)
}

type booksResponse struct {
	Searchtype  string     `json:"searchtype"`
	Searchterms string     `json:"searchterms"`
	Page        int        `json:"page"`
	Limit       int        `json:"limit"`
	Total       int        `json:"total"`
	Pages       int        `json:"pages"`
	Items       []bookItem `json:"items"`
}

func dedupeKey(b store.Book) string {
	auth := append([]string{}, b.Authors...)
	sort.Strings(auth)
	return strings.ToUpper(strings.TrimSpace(b.Title)) + "\x00" + strings.Join(auth, ",")
}

func dedupeConsecutive(books []store.Book) ([]store.Book, map[uint64]int) {
	counts := map[string]int{}
	for _, b := range books {
		counts[dedupeKey(b)]++
	}
	doubles := map[uint64]int{}
	out := make([]store.Book, 0, len(books))
	seen := map[string]bool{}
	for _, b := range books {
		k := dedupeKey(b)
		if seen[k] {
			continue
		}
		seen[k] = true
		if counts[k] > 1 {
			doubles[b.UID] = counts[k]
		}
		out = append(out, b)
	}
	return out, doubles
}

func duplicateBooks(tx *bolt.Tx, uidStr string) ([]store.Book, error) {
	uid, err := strconv.ParseUint(strings.TrimSpace(uidStr), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("bad book id for searchtype=d")
	}
	base, ok := store.GetBook(tx, uid)
	if !ok {
		return nil, nil
	}
	key := dedupeKey(base)
	var out []store.Book
	c := tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b store.Book
		if json.Unmarshal(v, &b) != nil || b.UID == uid || b.Avail == 0 {
			continue
		}
		if dedupeKey(b) == key {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Docdate > out[j].Docdate })
	return out, nil
}

func shelfBooks(tx *bolt.Tx, uids []uint64) []store.Book {
	var out []store.Book
	for _, uid := range uids {
		b, ok := store.GetBook(tx, uid)
		if !ok || b.Avail == 0 {
			continue
		}
		out = append(out, b)
	}
	return out
}

func bookByID(tx *bolt.Tx, uidStr string) ([]store.Book, error) {
	uid, err := strconv.ParseUint(strings.TrimSpace(uidStr), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("bad book id for searchtype=i")
	}
	if b, ok := store.GetBook(tx, uid); ok {
		return []store.Book{b}, nil
	}
	return nil, nil
}
