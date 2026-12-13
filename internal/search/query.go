package search

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

type Kind int

const (
	KindContains Kind = iota
	KindPrefix
	KindExact
)

func ParseKind(s string) (Kind, bool) {
	switch s {
	case "m":
		return KindContains, true
	case "b":
		return KindPrefix, true
	case "e":
		return KindExact, true
	}
	return KindContains, false
}

func MatchKind(kind Kind, st, q string) bool {
	return matchKind(kind, st, q)
}

func matchKind(kind Kind, st, q string) bool {
	switch kind {
	case KindContains:
		return strings.Contains(st, q)
	case KindPrefix:
		return strings.HasPrefix(st, q)
	case KindExact:
		return st == q
	}
	return false
}

type hit struct {
	uid     uint64
	st      string
	docdate string
}

func parseTuidValue(v []byte) (st, docdate string, avail int, ok bool) {
	parts := bytes.SplitN(v, []byte{0}, 3)
	if len(parts) != 3 {
		return "", "", 0, false
	}
	a, err := strconv.Atoi(string(parts[2]))
	if err != nil {
		return "", "", 0, false
	}
	return string(parts[0]), string(parts[1]), a, true
}

func parseTtlValue(v []byte) (docdate string, avail int, ok bool) {
	parts := bytes.SplitN(v, []byte{0}, 2)
	if len(parts) != 2 {
		return "", 0, false
	}
	a, err := strconv.Atoi(string(parts[1]))
	if err != nil {
		return "", 0, false
	}
	return string(parts[0]), a, true
}

func sortHits(hits []hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].st != hits[j].st {
			return hits[i].st < hits[j].st
		}
		if hits[i].docdate != hits[j].docdate {
			return hits[i].docdate > hits[j].docdate
		}
		return hits[i].uid < hits[j].uid
	})
}

func fetchHits(tx *bolt.Tx, hits []hit) []store.Book {
	out := make([]store.Book, 0, len(hits))
	for _, h := range hits {
		if b, ok := store.GetBook(tx, h.uid); ok {
			out = append(out, b)
		}
	}
	return out
}

func pageSliceHits(hits []hit, page, limit int) ([]hit, int) {
	total := len(hits)
	pages := (total + limit - 1) / limit
	if page > pages {
		page = pages
	}
	if page < 1 {
		page = 1
	}
	start := (page - 1) * limit
	end := start + limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	if start >= end {
		return nil, page
	}
	return hits[start:end], page
}

func prefixHits(tx *bolt.Tx, q string, filterAvail bool) ([]hit, error) {
	c := tx.Bucket([]byte("ttl")).Cursor()
	hits := make([]hit, 0, 16)
	for k, v := c.Seek([]byte(q)); k != nil && strings.HasPrefix(string(k), q); k, v = c.Next() {
		if len(k) <= 21 {
			continue
		}
		uid, err := strconv.ParseUint(string(k[len(k)-20:]), 10, 64)
		if err != nil {
			continue
		}
		docdate, avail, ok := parseTtlValue(v)
		if !ok {
			continue
		}
		if filterAvail && avail == 0 {
			continue
		}
		hits = append(hits, hit{uid: uid, st: string(k[:len(k)-21]), docdate: docdate})
	}
	return hits, nil
}

func scanHits(tx *bolt.Tx, kind Kind, q string, filterAvail bool) ([]hit, error) {
	c := tx.Bucket([]byte("tuid")).Cursor()
	hits := make([]hit, 0, 16)
	for k, v := c.First(); k != nil; k, v = c.Next() {
		st, docdate, avail, ok := parseTuidValue(v)
		if !ok {
			continue
		}
		if filterAvail && avail == 0 {
			continue
		}
		if !matchKind(kind, st, q) {
			continue
		}
		uid, err := strconv.ParseUint(string(k), 10, 64)
		if err != nil {
			continue
		}
		hits = append(hits, hit{uid: uid, st: st, docdate: docdate})
	}
	return hits, nil
}

func searchHits(tx *bolt.Tx, kind Kind, q string, filterAvail bool) ([]hit, error) {
	if kind == KindPrefix {
		return prefixHits(tx, q, filterAvail)
	}
	if cands, indexed := candidates(tx, q); indexed {
		b := tx.Bucket([]byte("tuid"))
		hits := make([]hit, 0, len(cands))
		for _, uid := range cands {
			v := b.Get(store.UIDKey(uid))
			if v == nil {
				continue
			}
			st, docdate, avail, ok := parseTuidValue(v)
			if !ok {
				continue
			}
			if filterAvail && avail == 0 {
				continue
			}
			if !matchKind(kind, st, q) {
				continue
			}
			hits = append(hits, hit{uid: uid, st: st, docdate: docdate})
		}
		return hits, nil
	}
	return scanHits(tx, kind, q, filterAvail)
}

func tuidPage(tx *bolt.Tx, page, limit int) []store.Book {
	offset := (page - 1) * limit
	c := tx.Bucket([]byte("tuid")).Cursor()
	skipped := 0
	var uids []uint64
	for k, v := c.First(); k != nil; k, v = c.Next() {
		_, _, avail, ok := parseTuidValue(v)
		if !ok || avail == 0 {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		uid, err := strconv.ParseUint(string(k), 10, 64)
		if err != nil {
			continue
		}
		uids = append(uids, uid)
		if len(uids) >= limit {
			break
		}
	}
	out := make([]store.Book, 0, len(uids))
	for _, uid := range uids {
		if b, ok := store.GetBook(tx, uid); ok {
			out = append(out, b)
		}
	}
	return out
}

func m2mUIDs(tx *bolt.Tx, bucket, key string) []uint64 {
	prefix := []byte(key + "\x00")
	var out []uint64
	c := tx.Bucket([]byte(bucket)).Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		out = append(out, uid)
	}
	return out
}

func hitsForUIDs(tx *bolt.Tx, uids []uint64, filterAvail bool) []hit {
	b := tx.Bucket([]byte("tuid"))
	hits := make([]hit, 0, len(uids))
	seen := make(map[uint64]struct{}, len(uids))
	for _, uid := range uids {
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		v := b.Get(store.UIDKey(uid))
		if v == nil {
			continue
		}
		st, docdate, avail, ok := parseTuidValue(v)
		if !ok {
			continue
		}
		if filterAvail && avail == 0 {
			continue
		}
		hits = append(hits, hit{uid: uid, st: st, docdate: docdate})
	}
	return hits
}

func loadUIDs(tx *bolt.Tx, bucket, prefix string) []uint64 {
	b := tx.Bucket([]byte(bucket))
	var out []uint64
	c := b.Cursor()
	for k, v := c.Seek([]byte(prefix)); k != nil && strings.HasPrefix(string(k), prefix); k, v = c.Next() {
		if len(k) == len(prefix) {
			continue
		}
		for _, u := range decodeUIDs(v) {
			if u != 0 {
				out = append(out, u)
			}
		}
	}
	return out
}

func candidates(tx *bolt.Tx, q string) ([]uint64, bool) {
	tris := Trigrams(q)
	if len(tris) == 0 {
		return nil, false
	}
	lists := make([][]uint64, 0, len(tris))
	for _, t := range tris {
		l := loadUIDs(tx, "tok", t+"\x00")
		if len(l) == 0 {
			return nil, true
		}
		lists = append(lists, l)
	}
	sort.SliceStable(lists, func(i, j int) bool { return len(lists[i]) < len(lists[j]) })
	base := lists[0]
	sets := make([]map[uint64]struct{}, 0, len(lists)-1)
	for _, l := range lists[1:] {
		m := make(map[uint64]struct{}, len(l))
		for _, uid := range l {
			m[uid] = struct{}{}
		}
		sets = append(sets, m)
	}
	out := make([]uint64, 0, len(base))
	for _, uid := range base {
		ok := true
		for _, m := range sets {
			if _, found := m[uid]; !found {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, uid)
		}
	}
	return out, true
}

func allBookUIDs(tx *bolt.Tx) []uint64 {
	var out []uint64
	c := tx.Bucket([]byte("books")).Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k), 10, 64)
		if err == nil {
			out = append(out, uid)
		}
	}
	return out
}

func sortByTitleDescDate(books []store.Book) {
	sort.SliceStable(books, func(i, j int) bool {
		si, sj := SearchTitle(books[i].Title), SearchTitle(books[j].Title)
		if si != sj {
			return si < sj
		}
		if books[i].Docdate != books[j].Docdate {
			return books[i].Docdate > books[j].Docdate
		}
		return books[i].UID < books[j].UID
	})
}

func SearchBooks(tx *bolt.Tx, kind Kind, terms string) ([]store.Book, error) {
	q := strings.ToUpper(terms)
	if indexReady(tx) {
		hits, err := searchHits(tx, kind, q, false)
		if err != nil {
			return nil, err
		}
		sortHits(hits)
		return fetchHits(tx, hits), nil
	}
	var uids []uint64
	if cands, indexed := candidates(tx, q); indexed {
		uids = cands
	} else {
		uids = allBookUIDs(tx)
	}
	out := make([]store.Book, 0, len(uids))
	for _, uid := range uids {
		b, ok := store.GetBook(tx, uid)
		if !ok {
			continue
		}
		if matchKind(kind, SearchTitle(b.Title), q) {
			out = append(out, b)
		}
	}
	sortByTitleDescDate(out)
	return out, nil
}

func SearchBooksPage(tx *bolt.Tx, kind Kind, terms string, page, limit int) ([]store.Book, int, int, error) {
	return searchBooksPage(tx, kind, terms, page, limit, true)
}

func SearchBooksPageForAdmin(tx *bolt.Tx, kind Kind, terms string, page, limit int) ([]store.Book, int, int, error) {
	return searchBooksPage(tx, kind, terms, page, limit, false)
}

func searchBooksPage(tx *bolt.Tx, kind Kind, terms string, page, limit int, filterAvail bool) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	q := strings.ToUpper(terms)
	if q == "" {
		if !filterAvail {
			return AllBooksPage(tx, page, limit)
		}
		total := liveBookTotal(tx)
		pages := (total + limit - 1) / limit
		if page > pages {
			page = pages
		}
		if page < 1 {
			page = 1
		}
		if indexReady(tx) {
			return tuidPage(tx, page, limit), total, page, nil
		}
		return cursorPage(tx, page, limit), total, page, nil
	}
	if indexReady(tx) {
		hits, err := searchHits(tx, kind, q, filterAvail)
		if err != nil {
			return nil, 0, 0, err
		}
		sortHits(hits)
		sel, page := pageSliceHits(hits, page, limit)
		return fetchHits(tx, sel), len(hits), page, nil
	}
	var out []store.Book
	if cands, indexed := candidates(tx, q); indexed {
		for _, uid := range cands {
			b, ok := store.GetBook(tx, uid)
			if !ok || (filterAvail && b.Avail == 0) {
				continue
			}
			if matchKind(kind, SearchTitle(b.Title), q) {
				out = append(out, b)
			}
		}
	} else {
		c := tx.Bucket([]byte("books")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var b store.Book
			if json.Unmarshal(v, &b) != nil || (filterAvail && b.Avail == 0) {
				continue
			}
			if matchKind(kind, SearchTitle(b.Title), q) {
				out = append(out, b)
			}
		}
	}
	sortByTitleDescDate(out)
	books, page := pageSlice(out, page, limit)
	return books, len(out), page, nil
}

func liveBookTotal(tx *bolt.Tx) int {
	if c, ok := store.GetCounter(tx, "allbooks"); ok {
		return int(c.Value)
	}
	var n int
	c := tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b store.Book
		if json.Unmarshal(v, &b) == nil && b.Avail != 0 {
			n++
		}
	}
	return n
}

func cursorPage(tx *bolt.Tx, page, limit int) []store.Book {
	offset := (page - 1) * limit
	var out []store.Book
	skipped := 0
	c := tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b store.Book
		if json.Unmarshal(v, &b) != nil || b.Avail == 0 {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		out = append(out, b)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func AllBooksPage(tx *bolt.Tx, page, limit int) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	c := tx.Bucket([]byte("books")).Cursor()
	var total int
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		total++
	}
	pages := (total + limit - 1) / limit
	if pages > 0 && page > pages {
		page = pages
	}
	if page < 1 {
		page = 1
	}
	start := (page - 1) * limit
	skipped := 0
	out := make([]store.Book, 0, limit)
	c = tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if len(out) >= limit {
			break
		}
		if skipped < start {
			skipped++
			continue
		}
		var b store.Book
		if json.Unmarshal(v, &b) != nil {
			continue
		}
		out = append(out, b)
	}
	return out, total, page, nil
}

func pageSlice(all []store.Book, page, limit int) ([]store.Book, int) {
	total := len(all)
	pages := (total + limit - 1) / limit
	if page > pages {
		page = pages
	}
	if page < 1 {
		page = 1
	}
	start := (page - 1) * limit
	end := start + limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	if start >= end {
		return nil, page
	}
	return all[start:end], page
}

func m2mBooks(tx *bolt.Tx, bucket string, key string, filterAvail bool) ([]store.Book, error) {
	prefix := []byte(key + "\x00")
	var out []store.Book
	c := tx.Bucket([]byte(bucket)).Cursor()
	for k, _ := c.Seek(prefix); k != nil && strings.HasPrefix(string(k), string(prefix)); k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		if b, ok := store.GetBook(tx, uid); ok && (!filterAvail || b.Avail != 0) {
			out = append(out, b)
		}
	}
	sortByTitleDescDate(out)
	return out, nil
}

func CountLive(tx *bolt.Tx, bucket, name string) int {
	prefix := []byte(name + "\x00")
	n := 0
	c := tx.Bucket([]byte(bucket)).Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		if b, ok := store.GetBook(tx, uid); ok && b.Avail != 0 {
			n++
		}
	}
	return n
}

func searchBooksByAuthor(tx *bolt.Tx, name string, filterAvail bool) ([]store.Book, error) {
	trimmed := strings.TrimSpace(name)
	books, err := m2mBooks(tx, "author_books", trimmed, filterAvail)
	if err != nil {
		return nil, err
	}
	if len(books) > 0 || trimmed == "" {
		return books, nil
	}
	c := tx.Bucket([]byte("authors")).Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		key := string(k)
		if !strings.EqualFold(strings.TrimSpace(key), trimmed) {
			continue
		}
		more, err := m2mBooks(tx, "author_books", key, filterAvail)
		if err != nil {
			return nil, err
		}
		books = append(books, more...)
	}
	sortByTitleDescDate(books)
	return books, nil
}

func SearchBooksByAuthor(tx *bolt.Tx, name string) ([]store.Book, error) {
	return searchBooksByAuthor(tx, name, true)
}

func searchBooksByGenre(tx *bolt.Tx, genre string, filterAvail bool) ([]store.Book, error) {
	return m2mBooks(tx, "genre_books", genre, filterAvail)
}

func SearchBooksByGenre(tx *bolt.Tx, genre string) ([]store.Book, error) {
	return searchBooksByGenre(tx, genre, true)
}

func searchBooksBySeries(tx *bolt.Tx, series string, filterAvail bool) ([]store.Book, error) {
	prefix := []byte(series + "\x00")
	type item struct {
		b   store.Book
		sno int
		pos int
	}
	var items []item
	c := tx.Bucket([]byte("series_books")).Cursor()
	for k, v := c.Seek(prefix); k != nil && strings.HasPrefix(string(k), string(prefix)); k, v = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		if b, ok := store.GetBook(tx, uid); ok && (!filterAvail || b.Avail != 0) {
			sno, _ := strconv.Atoi(string(v))
			items = append(items, item{b: b, sno: sno})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].sno != items[j].sno {
			return items[i].sno < items[j].sno
		}
		si, sj := SearchTitle(items[i].b.Title), SearchTitle(items[j].b.Title)
		if si != sj {
			return si < sj
		}
		if items[i].b.Docdate != items[j].b.Docdate {
			return items[i].b.Docdate > items[j].b.Docdate
		}
		return items[i].b.UID < items[j].b.UID
	})
	out := make([]store.Book, 0, len(items))
	for _, it := range items {
		out = append(out, it.b)
	}
	return out, nil
}

func SearchBooksBySeries(tx *bolt.Tx, series string) ([]store.Book, error) {
	return searchBooksBySeries(tx, series, true)
}

func filterAvailBooks(books []store.Book) []store.Book {
	out := make([]store.Book, 0, len(books))
	for _, b := range books {
		if b.Avail != 0 {
			out = append(out, b)
		}
	}
	return out
}

func SearchGenrePage(tx *bolt.Tx, genre string, page, limit int) ([]store.Book, int, int, error) {
	return searchGenrePage(tx, genre, page, limit, true)
}

func SearchGenrePageForAdmin(tx *bolt.Tx, genre string, page, limit int) ([]store.Book, int, int, error) {
	return searchGenrePage(tx, genre, page, limit, false)
}

func searchGenrePage(tx *bolt.Tx, genre string, page, limit int, filterAvail bool) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	if indexReady(tx) {
		hits := hitsForUIDs(tx, m2mUIDs(tx, "genre_books", genre), filterAvail)
		sortHits(hits)
		sel, page := pageSliceHits(hits, page, limit)
		return fetchHits(tx, sel), len(hits), page, nil
	}
	books, err := searchBooksByGenre(tx, genre, filterAvail)
	if err != nil {
		return nil, 0, 0, err
	}
	sel, page := pageSlice(books, page, limit)
	return sel, len(books), page, nil
}

func SearchAuthorPage(tx *bolt.Tx, name string, page, limit int) ([]store.Book, int, int, error) {
	return searchAuthorPage(tx, name, page, limit, true)
}

func SearchAuthorPageForAdmin(tx *bolt.Tx, name string, page, limit int) ([]store.Book, int, int, error) {
	return searchAuthorPage(tx, name, page, limit, false)
}

func searchAuthorPage(tx *bolt.Tx, name string, page, limit int, filterAvail bool) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	trimmed := strings.TrimSpace(name)
	if indexReady(tx) {
		uids := m2mUIDs(tx, "author_books", trimmed)
		if len(uids) == 0 && trimmed != "" {
			c := tx.Bucket([]byte("authors")).Cursor()
			for k, _ := c.First(); k != nil; k, _ = c.Next() {
				key := string(k)
				if strings.EqualFold(strings.TrimSpace(key), trimmed) {
					uids = append(uids, m2mUIDs(tx, "author_books", key)...)
				}
			}
		}
		hits := hitsForUIDs(tx, uids, filterAvail)
		sortHits(hits)
		sel, page := pageSliceHits(hits, page, limit)
		return fetchHits(tx, sel), len(hits), page, nil
	}
	books, err := searchBooksByAuthor(tx, trimmed, filterAvail)
	if err != nil {
		return nil, 0, 0, err
	}
	sel, page := pageSlice(books, page, limit)
	return sel, len(books), page, nil
}

type seriesHit struct {
	hit
	sno int
}

func SearchSeriesPage(tx *bolt.Tx, series string, page, limit int) ([]store.Book, int, int, error) {
	return searchSeriesPage(tx, series, page, limit, true)
}

func SearchSeriesPageForAdmin(tx *bolt.Tx, series string, page, limit int) ([]store.Book, int, int, error) {
	return searchSeriesPage(tx, series, page, limit, false)
}

func searchSeriesPage(tx *bolt.Tx, series string, page, limit int, filterAvail bool) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	if indexReady(tx) {
		prefix := []byte(series + "\x00")
		c := tx.Bucket([]byte("series_books")).Cursor()
		tb := tx.Bucket([]byte("tuid"))
		var shs []seriesHit
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
			if err != nil {
				continue
			}
			tv := tb.Get(store.UIDKey(uid))
			if tv == nil {
				continue
			}
			st, docdate, avail, ok := parseTuidValue(tv)
			if !ok || (filterAvail && avail == 0) {
				continue
			}
			sno, _ := strconv.Atoi(string(v))
			shs = append(shs, seriesHit{hit: hit{uid: uid, st: st, docdate: docdate}, sno: sno})
		}
		sort.SliceStable(shs, func(i, j int) bool {
			if shs[i].sno != shs[j].sno {
				return shs[i].sno < shs[j].sno
			}
			if shs[i].st != shs[j].st {
				return shs[i].st < shs[j].st
			}
			if shs[i].docdate != shs[j].docdate {
				return shs[i].docdate > shs[j].docdate
			}
			return shs[i].uid < shs[j].uid
		})
		total := len(shs)
		pages := (total + limit - 1) / limit
		if page > pages {
			page = pages
		}
		if page < 1 {
			page = 1
		}
		start := (page - 1) * limit
		end := start + limit
		if start > total {
			start = total
		}
		if end > total {
			end = total
		}
		if start >= end {
			return nil, total, page, nil
		}
		hits := make([]hit, 0, end-start)
		for _, sh := range shs[start:end] {
			hits = append(hits, sh.hit)
		}
		return fetchHits(tx, hits), total, page, nil
	}
	books, err := searchBooksBySeries(tx, series, filterAvail)
	if err != nil {
		return nil, 0, 0, err
	}
	sel, page := pageSlice(books, page, limit)
	return sel, len(books), page, nil
}

func CatalogBooksPage(tx *bolt.Tx, cat string, page, limit int) ([]store.Book, int, int, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 60
	}
	if indexReady(tx) {
		prefix := []byte(cat + "\x00")
		c := tx.Bucket([]byte("cat_books")).Cursor()
		tb := tx.Bucket([]byte("tuid"))
		hits := make([]hit, 0, 16)
		for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
			if err != nil {
				continue
			}
			v := tb.Get(store.UIDKey(uid))
			if v == nil {
				continue
			}
			st, docdate, avail, ok := parseTuidValue(v)
			if !ok || avail == 0 {
				continue
			}
			hits = append(hits, hit{uid: uid, st: st, docdate: docdate})
		}
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].st != hits[j].st {
				return hits[i].st < hits[j].st
			}
			return hits[i].uid < hits[j].uid
		})
		sel, page := pageSliceHits(hits, page, limit)
		return fetchHits(tx, sel), len(hits), page, nil
	}
	c := tx.Bucket([]byte("books")).Cursor()
	var books []store.Book
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b store.Book
		if json.Unmarshal(v, &b) != nil {
			continue
		}
		if b.Catalog == cat && b.Avail != 0 {
			books = append(books, b)
		}
	}
	sort.Slice(books, func(i, j int) bool {
		si, sj := SearchTitle(books[i].Title), SearchTitle(books[j].Title)
		if si != sj {
			return si < sj
		}
		return books[i].UID < books[j].UID
	})
	sel, page := pageSlice(books, page, limit)
	return sel, len(books), page, nil
}
