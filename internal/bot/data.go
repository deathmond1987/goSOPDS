package bot

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/covers"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

const (
	maxFacets        = 1000
	authorFacetLimit = 100
	authorBookLimit  = 500
	titleBookLimit   = 10
	queryCacheMax    = 10
	queryCacheTTL    = 48 * time.Hour
)

type facetHit struct {
	Name  string
	Books []store.Book
}

type queryCacheEntry struct {
	q     string
	ts    time.Time
	items []searchResultItem
}

type queryCache struct {
	mu      sync.Mutex
	entries []queryCacheEntry
}

func (c *queryCache) get(q string) ([]searchResultItem, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.entries {
		if c.entries[i].q == q {
			e := c.entries[i]
			c.entries = append(c.entries[:i], c.entries[i+1:]...)
			c.entries = append(c.entries, e)
			if time.Since(e.ts) <= queryCacheTTL {
				return e.items, true
			}
			return nil, false
		}
	}
	return nil, false
}

func (c *queryCache) put(q string, items []searchResultItem) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, queryCacheEntry{q: q, ts: time.Now(), items: items})
	for len(c.entries) > queryCacheMax {
		c.entries = c.entries[1:]
	}
}

func (c *queryCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
}

func ttlAvailable(v []byte) bool {
	parts := bytes.SplitN(v, []byte{0}, 2)
	if len(parts) != 2 {
		return false
	}
	n, err := strconv.Atoi(string(parts[1]))
	if err != nil {
		return false
	}
	return n != 0
}

func (b *Bot) genreMap(tx *bolt.Tx) map[string]string {
	out := map[string]string{}
	gb := tx.Bucket([]byte("genres"))
	if gb == nil {
		return out
	}
	_ = gb.ForEach(func(k, v []byte) error {
		var rec store.GenreRec
		if json.Unmarshal(v, &rec) != nil {
			return nil
		}
		name := rec.Subsection
		if name == "" {
			name = rec.Genre
		}
		if name == "" {
			name = string(k)
		}
		out[string(k)] = name
		return nil
	})
	return out
}

func (b *Bot) titleFacets(tx *bolt.Tx, variant string, facetLimit, bookLimit int) []facetHit {
	q := strings.ToUpper(strings.TrimSpace(variant))
	if q == "" {
		return nil
	}
	if facetLimit <= 0 || facetLimit > maxFacets {
		facetLimit = maxFacets
	}
	ttl := tx.Bucket([]byte("ttl"))
	if ttl == nil {
		return nil
	}
	var order []string
	groups := map[string][]uint64{}
	c := ttl.Cursor()
	for k, v := c.Seek([]byte(q)); k != nil && strings.HasPrefix(string(k), q); k, v = c.Next() {
		if len(k) <= 21 {
			continue
		}
		uid, err := strconv.ParseUint(string(k[len(k)-20:]), 10, 64)
		if err != nil {
			continue
		}
		if !ttlAvailable(v) {
			continue
		}
		st := string(k[:len(k)-21])
		if _, seen := groups[st]; !seen {
			if len(order) >= facetLimit {
				continue
			}
			order = append(order, st)
		}
		if bookLimit > 0 && len(groups[st]) >= bookLimit {
			continue
		}
		groups[st] = append(groups[st], uid)
	}
	out := make([]facetHit, 0, len(order))
	for _, st := range order {
		books := make([]store.Book, 0, len(groups[st]))
		for _, uid := range groups[st] {
			if bk, ok := store.GetBook(tx, uid); ok {
				books = append(books, bk)
			}
		}
		if len(books) == 0 {
			continue
		}
		out = append(out, facetHit{Name: books[0].Title, Books: books})
	}
	return out
}

func facetNames(tx *bolt.Tx, bucket, variant string, facetLimit int) []string {
	q := strings.ToLower(strings.TrimSpace(variant))
	if q == "" {
		return nil
	}
	src := tx.Bucket([]byte(bucket))
	if src == nil {
		return nil
	}
	var names []string
	_ = src.ForEach(func(k, _ []byte) error {
		if len(names) >= facetLimit {
			return errStop
		}
		name := string(k)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), q) {
			names = append(names, name)
		}
		return nil
	})
	if len(names) > maxFacets {
		names = names[:maxFacets]
	}
	return names
}

func (b *Bot) authorFacets(tx *bolt.Tx, variant string, facetLimit, bookLimit int) []facetHit {
	names := facetNames(tx, "authors", variant, facetLimit)
	out := make([]facetHit, 0, len(names))
	for _, name := range names {
		books, err := search.SearchBooksByAuthor(tx, name)
		if err != nil || len(books) == 0 {
			continue
		}
		if bookLimit > 0 && len(books) > bookLimit {
			books = books[:bookLimit]
		}
		out = append(out, facetHit{Name: name, Books: books})
	}
	return out
}

func (b *Bot) seriesFacets(tx *bolt.Tx, variant string, facetLimit, bookLimit int) []facetHit {
	names := facetNames(tx, "series", variant, facetLimit)
	out := make([]facetHit, 0, len(names))
	for _, name := range names {
		books, err := search.SearchBooksBySeries(tx, name)
		if err != nil || len(books) == 0 {
			continue
		}
		if bookLimit > 0 && len(books) > bookLimit {
			books = books[:bookLimit]
		}
		out = append(out, facetHit{Name: name, Books: books})
	}
	return out
}

func (b *Bot) searchByType(tx *bolt.Tx, searchType, variant string, bs botSettings) []facetHit {
	switch searchType {
	case "title":
		return b.titleFacets(tx, variant, bs.maxSearchResults, titleBookLimit)
	case "author":
		return b.authorFacets(tx, variant, authorFacetLimit, authorBookLimit)
	case "series":
		return b.seriesFacets(tx, variant, bs.maxSearchResults, 0)
	}
	return nil
}

func (b *Bot) bookInfoOf(bk store.Book) bookInfo {
	info := bookInfo{
		UID:             string(store.UIDKey(bk.UID)),
		Title:           bk.Title,
		Author:          strings.Join(bk.Authors, ", "),
		Genre:           strings.Join(bk.Genres, ", "),
		PublicationDate: bk.Docdate,
		Size:            bk.Filesize,
		Ext:             bk.Ext,
		Language:        bk.Lang,
		Annotation:      bk.Annotation,
	}
	if len(bk.Series) > 0 {
		info.Series = bk.Series[0].Ser
		info.Serno = bk.Series[0].No
	}
	return info
}

func (b *Bot) booksInfo(books []store.Book) []bookInfo {
	if len(books) == 0 {
		return nil
	}
	covers.EnsureAnnotations(b.st, b.cfg.RootLib, books)
	out := make([]bookInfo, 0, len(books))
	for _, bk := range books {
		out = append(out, b.bookInfoOf(bk))
	}
	return out
}

func searchTypeOf(results []searchResultItem) string {
	if len(results) == 1 {
		return results[0].Type
	}
	if len(results) > 1 {
		hasAuthor, hasSeries, hasTitle := false, false, false
		seriesBooks, titleBooks, authorBooks := 0, 0, 0
		for _, r := range results {
			switch r.Type {
			case "author":
				hasAuthor = true
				authorBooks += len(r.Data)
			case "series":
				hasSeries = true
				seriesBooks += len(r.Data)
			case "title":
				hasTitle = true
				titleBooks += len(r.Data)
			}
		}
		switch {
		case hasAuthor && !hasSeries && !hasTitle:
			return "author"
		case hasSeries && !hasAuthor && !hasTitle:
			return "series"
		case hasTitle && !hasAuthor && !hasSeries:
			return "title"
		case hasSeries && seriesBooks > max(titleBooks, authorBooks):
			return "series"
		}
	}
	return "mixed"
}

var searchTypePriority = []string{"series", "title", "author"}

func (b *Bot) searchAll(query string, bs botSettings) ([]searchResultItem, string) {
	if items, ok := b.cache.get(query); ok {
		return items, searchTypeOf(items)
	}
	variants := generateSearchVariants(query)
	for _, st := range searchTypePriority {
		results := b.searchTypeItems(st, variants, bs)
		if len(results) > 0 {
			b.cache.put(query, results)
			return results, st
		}
	}
	b.cache.put(query, nil)
	return nil, "mixed"
}

func (b *Bot) searchTypeItems(searchType string, variants []string, bs botSettings) []searchResultItem {
	for _, variant := range variants {
		var facets []facetHit
		_ = b.st.View(func(tx *bolt.Tx) error {
			facets = b.searchByType(tx, searchType, variant, bs)
			return nil
		})
		if len(facets) == 0 {
			continue
		}
		results := make([]searchResultItem, 0, len(facets))
		for _, fh := range facets {
			results = append(results, searchResultItem{Type: searchType, Name: fh.Name, Data: b.booksInfo(fh.Books)})
		}
		return results
	}
	return nil
}
