package opds

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/dedupe"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

func catalogChildren(tx *bolt.Tx, parent string) []store.CatalogNode {
	b := tx.Bucket([]byte("catalog"))
	if b == nil {
		return nil
	}
	var out []store.CatalogNode
	c := b.Cursor()
	if parent == "" || parent == "." {
		for k, v := c.First(); k != nil; k, v = c.Next() {
			if bytes.Contains(k, []byte("/")) {
				continue
			}
			var n store.CatalogNode
			if json.Unmarshal(v, &n) != nil {
				continue
			}
			if n.Parent == parent {
				out = append(out, n)
			}
		}
	} else {
		prefix := []byte(parent + "/")
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			if bytes.Contains(k[len(prefix):], []byte("/")) {
				continue
			}
			var n store.CatalogNode
			if json.Unmarshal(v, &n) != nil {
				continue
			}
			if n.Parent == parent {
				out = append(out, n)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func catalogBooks(tx *bolt.Tx, catPath string) []store.Book {
	prefix := []byte(catPath + "\x00")
	var out []store.Book
	c := tx.Bucket([]byte("cat_books")).Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		if b, ok := store.GetBook(tx, uid); ok && b.Avail != 0 {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := search.SearchTitle(out[i].Title), search.SearchTitle(out[j].Title)
		if si != sj {
			return si < sj
		}
		return out[i].UID < out[j].UID
	})
	return out
}

func genreRec(tx *bolt.Tx, slug string) (store.GenreRec, bool) {
	raw := tx.Bucket([]byte("genres")).Get([]byte(slug))
	if raw == nil {
		return store.GenreRec{}, false
	}
	var r store.GenreRec
	if json.Unmarshal(raw, &r) != nil {
		return store.GenreRec{}, false
	}
	return r, true
}

func genreSubsection(tx *bolt.Tx, slug string) string {
	if r, ok := genreRec(tx, slug); ok && r.Subsection != "" {
		return r.Subsection
	}
	return slug
}

func rfc3339(s string) string {
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339)
	}
	return s
}

func (s *Server) bookEntry(tx *bolt.Tx, b store.Book, ds deliverySettings) Entry {
	e := Entry{
		ID:          "b:" + strconv.FormatUint(b.UID, 10),
		Title:       b.Title,
		Updated:     rfc3339(b.Registerdate),
		Content:     s.bookContent(tx, b),
		ContentType: "text/html",
	}
	if e.Updated == "" {
		e.Updated = s.nowRFC3339()
	}
	for _, a := range b.Authors {
		e.Authors = append(e.Authors, AuthorLink{
			Name:  a,
			Href:  "/opds/v2/search/books/a/" + escSeg(a) + "/",
			Title: fmt.Sprintf(strAllBooksBy, a),
		})
	}
	for _, g := range b.Genres {
		e.Categories = append(e.Categories, genreSubsection(tx, g))
	}
	e.Alternate = fmt.Sprintf("/opds/v2/download/%d/0/", b.UID)
	mime := mimeFor(b.Ext)
	e.Links = append(e.Links, Link{Rel: relAcqOpenAccess, Href: e.Alternate, Type: mime})
	if !nozipFormats[strings.ToLower(b.Ext)] {
		e.Links = append(e.Links, Link{Rel: relAcqOpenAccess, Href: fmt.Sprintf("/opds/v2/download/%d/1/", b.UID), Type: zipMimeFor(mime)})
	}
	if s.cv.HasCover(b.UID) {
		e.Links = append(e.Links,
			Link{Rel: relImage, Href: fmt.Sprintf("/opds/v2/cover/%d/", b.UID), Type: "image/jpeg"},
			Link{Rel: relThumbnail, Href: fmt.Sprintf("/opds/v2/thumb/%d/", b.UID), Type: "image/jpeg"},
		)
	}
	if ds.fb2toepub != "" && strings.EqualFold(b.Ext, "fb2") {
		e.Links = append(e.Links, Link{Rel: relAcqOpenAccess, Href: fmt.Sprintf("/opds/v2/convert/%d/epub/", b.UID), Type: mimeEPUB})
	}
	if ds.fb2tomobi != "" && strings.EqualFold(b.Ext, "fb2") {
		e.Links = append(e.Links, Link{Rel: relAcqOpenAccess, Href: fmt.Sprintf("/opds/v2/convert/%d/mobi/", b.UID), Type: mimeMOBI})
	}
	return e
}

func (s *Server) bookContent(tx *bolt.Tx, b store.Book) string {
	var sb strings.Builder
	sb.WriteString("<b> Book name: </b>" + html.EscapeString(b.Title) + "<br/>")
	if len(b.Authors) > 0 {
		auth := make([]string, 0, len(b.Authors))
		for _, a := range b.Authors {
			auth = append(auth, html.EscapeString(a))
		}
		sb.WriteString("<b>Authors: </b>" + strings.Join(auth, ", ") + "<br/>")
	}
	if len(b.Genres) > 0 {
		subs := make([]string, 0, len(b.Genres))
		for _, g := range b.Genres {
			subs = append(subs, html.EscapeString(genreSubsection(tx, g)))
		}
		sb.WriteString("<b>Genres: </b>" + strings.Join(subs, ", ") + "<br/>")
	}
	if len(b.Series) > 0 {
		names := make([]string, 0, len(b.Series))
		nos := make([]string, 0, len(b.Series))
		for _, sr := range b.Series {
			names = append(names, html.EscapeString(sr.Ser))
			nos = append(nos, strconv.Itoa(sr.No))
		}
		sb.WriteString("<b>Series: </b>" + strings.Join(names, ", ") + "<br/>")
		sb.WriteString("<b>No in Series: </b>" + strings.Join(nos, ", ") + "<br/>")
	}
	sb.WriteString("<b>File: </b>" + html.EscapeString(b.Filename) + "<br/>")
	sb.WriteString("<b>File size: </b>" + strconv.FormatInt(b.Filesize/1000, 10) + "<br/>")
	sb.WriteString("<b>Changes date: </b>" + html.EscapeString(b.Docdate) + "<br/>")
	sb.WriteString("<p class='book'>" + html.EscapeString(b.Annotation) + "</p>")
	return sb.String()
}

func navEntry(id, title, link, content, contentType string) Entry {
	return Entry{
		ID:          id,
		Title:       title,
		Alternate:   link,
		Links:       []Link{{Rel: relSubsection, Href: link, Type: navLinkType}},
		Content:     content,
		ContentType: contentType,
	}
}

func (s *Server) mainFeed(w http.ResponseWriter, r *http.Request) {
	var counters map[string]int64
	s.st.View(func(tx *bolt.Tx) error {
		counters = map[string]int64{}
		for _, name := range []string{"allcatalogs", "allbooks", "allauthors", "allgenres", "allseries"} {
			if c, ok := store.GetCounter(tx, name); ok {
				counters[name] = c.Value
			}
		}
		return nil
	})
	get := func(name string) int64 { return counters[name] }

	items := []struct {
		id    int
		title string
		link  string
		descr string
		count int64
	}{
		{1, strByCatalogs, "/opds/v2/catalogs/",
			fmt.Sprintf("Catalogs: %d, books: %d.", get("allcatalogs"), get("allbooks")), get("allcatalogs")},
		{2, strByAuthors, "/opds/v2/authors/",
			fmt.Sprintf("Authors: %d.", get("allauthors")), get("allauthors")},
		{3, strByTitles, "/opds/v2/books/",
			fmt.Sprintf("Books: %d.", get("allbooks")), get("allbooks")},
		{4, strByGenres, "/opds/v2/genres/",
			fmt.Sprintf("Genres: %d.", get("allgenres")), get("allgenres")},
		{5, strBySeries, "/opds/v2/series/",
			fmt.Sprintf("Series: %d.", get("allseries")), get("allseries")},
	}

	now := s.nowRFC3339()
	f := s.feedBase(r, "/opds/v2/")
	for _, it := range items {
		e := navEntry(fmt.Sprintf("m:%d", it.id), it.title, it.link, it.descr, "text")
		e.Updated = now
		e.NoLinks = it.count == 0
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}

func (s *Server) catalogsFeed(w http.ResponseWriter, r *http.Request, catPath string, page int) {
	cfg := s.settings()
	if catPath == "" {
		catPath = "."
	}
	var (
		node     store.CatalogNode
		nodeOK   bool
		children []store.CatalogNode
		books    []store.Book
	)
	s.st.View(func(tx *bolt.Tx) error {
		node, nodeOK = store.GetCatalogNode(tx, catPath)
		if !nodeOK {
			return nil
		}
		children = catalogChildren(tx, catPath)
		books = catalogBooks(tx, catPath)
		return nil
	})
	if !nodeOK {
		http.NotFound(w, r)
		return
	}

	op := newCatalogPaginator(len(children), len(books), page, cfg.maxItems)
	selfPath := fmt.Sprintf("/opds/v2/catalogs/%s/%d/", escSeg(catPath), page)

	title := fmt.Sprintf("%s | %s", cfg.title, strByCatalogs)
	if node.Parent != "" {
		title = fmt.Sprintf("%s | %s | %s", cfg.title, strByCatalogs, catPath)
	}

	f := s.feedBase(r, selfPath)
	f.Title = title

	cFirst, cLast := op.childFirst, op.childLast
	for _, n := range children[cFirst:cLast] {
		link := "/opds/v2/catalogs/" + escSeg(n.Path) + "/"
		e := navEntry("c:"+n.Path, n.Name, link, n.Name, "text/html")
		e.Updated = s.nowRFC3339()
		f.Entries = append(f.Entries, e)
	}

	ds := loadDeliverySettings(s.st)
	bFirst, bLast := op.bookFirst, op.bookLast
	s.st.View(func(tx *bolt.Tx) error {
		for _, b := range books[bFirst:bLast] {
			f.Entries = append(f.Entries, s.bookEntry(tx, b, ds))
		}
		return nil
	})

	if op.hasPrevious {
		f.Prev = fmt.Sprintf("/opds/v2/catalogs/%s/%d/", escSeg(catPath), op.previousPageNumber)
	}
	if op.hasNext {
		f.Next = fmt.Sprintf("/opds/v2/catalogs/%s/%d/", escSeg(catPath), op.nextPageNumber)
	}
	s.renderFeed(w, f)
}

func (s *Server) langFeed(w http.ResponseWriter, r *http.Request, kind string) {
	cfg := s.settings()
	items := []struct {
		id    int
		title string
	}{
		{1, strCyrillic},
		{2, strLatin},
		{3, strDigits},
		{9, strOtherSymbols},
		{0, strShowAll},
	}
	now := s.nowRFC3339()
	f := s.feedBase(r, "/opds/v2/"+kind+"/")
	f.Title = fmt.Sprintf("%s | %s", cfg.title, strSelectLang)
	for _, it := range items {
		link := fmt.Sprintf("/opds/v2/%s/%d/", kind, it.id)
		e := navEntry(fmt.Sprintf("l:%d", it.id), it.title, link, "", "text")
		e.Updated = now
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}

func (s *Server) facetFeed(w http.ResponseWriter, r *http.Request, kind string, langCode int, chars string) {
	cfg := s.settings()
	var groups []search.FacetGroup
	s.st.View(func(tx *bolt.Tx) error {
		switch kind {
		case "authors":
			groups = AuthorFacetGroups(tx, langCode, chars)
		case "series":
			groups = SeriesFacetGroups(tx, langCode, chars)
		default:
			gs, err := search.FacetGroups(tx, langCode, chars)
			if err != nil {
				return err
			}
			groups = gs
		}
		return nil
	})
	if groups == nil {
		groups = []search.FacetGroup{}
	}

	l := len([]rune(chars)) + 1
	title := fmt.Sprintf("%s | %s", cfg.title, facetSelectTitle(kind))
	selfPath := "/opds/v2/" + kind + "/" + strconv.Itoa(langCode) + "/"
	if chars != "" {
		selfPath += escSeg(chars) + "/"
	}
	f := s.feedBase(r, selfPath)
	f.Title = title

	now := s.nowRFC3339()
	searchKind := "books"
	switch kind {
	case "authors":
		searchKind = "authors"
	case "series":
		searchKind = "series"
	}
	found := map[string]string{
		"books":   strFoundBooks,
		"authors": strFoundAuthors,
		"series":  strFoundSeries,
	}[searchKind]

	for _, g := range groups {
		titleFull := len([]rune(g.Key)) < l
		link := ""
		if g.Count >= cfg.splitItems && !titleFull {
			link = fmt.Sprintf("/opds/v2/%s/%d/%s/", kind, langCode, escSeg(g.Key))
		} else {
			typ := "b"
			if titleFull {
				typ = "e"
			}
			link = fmt.Sprintf("/opds/v2/search/%s/%s/%s/", searchKind, typ, escSeg(g.Key))
		}
		e := navEntry(link, g.Key, link, fmt.Sprintf(found, g.Count), "text")
		e.Updated = now
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}

func facetSelectTitle(kind string) string {
	switch kind {
	case "authors":
		return strSelectAuthors
	case "series":
		return strSelectSeries
	}
	return strSelectBooks
}

func sortFacetGroups(counts map[string]int) []search.FacetGroup {
	out := make([]search.FacetGroup, 0, len(counts))
	for key, count := range counts {
		out = append(out, search.FacetGroup{Key: key, Count: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func facetGroupKeys(tx *bolt.Tx, bucket, upperBucket string, langCode int, chars string) []search.FacetGroup {
	l := len([]rune(chars)) + 1
	q := strings.ToUpper(chars)
	counts := map[string]int{}
	src := tx.Bucket([]byte(bucket))
	ub := tx.Bucket([]byte(upperBucket))
	if src == nil || ub == nil || store.Count(tx, bucket) != store.Count(tx, upperBucket) {
		return facetGroupKeysScan(tx, bucket, langCode, chars, counts, l)
	}
	c := ub.Cursor()
	prefix := []byte(q)
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		i := bytes.IndexByte(k, 0)
		if i < 0 {
			continue
		}
		name := string(k[i+1:])
		if name == "" {
			continue
		}
		st := store.NameUpper(name)
		if !strings.HasPrefix(st, q) {
			continue
		}
		if langCode != 0 {
			var rec struct {
				LangCode int `json:"lang_code"`
			}
			raw := src.Get([]byte(name))
			if raw == nil || json.Unmarshal(raw, &rec) != nil || rec.LangCode != langCode {
				continue
			}
		}
		rs := []rune(st)
		end := l
		if end > len(rs) {
			end = len(rs)
		}
		counts[string(rs[:end])]++
	}
	return sortFacetGroups(counts)
}

func facetGroupKeysScan(tx *bolt.Tx, bucket string, langCode int, chars string, counts map[string]int, l int) []search.FacetGroup {
	q := strings.ToUpper(chars)
	c := tx.Bucket([]byte(bucket)).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		name := string(k)
		if name == "" {
			continue
		}
		st := store.NameUpper(name)
		if !strings.HasPrefix(st, q) {
			continue
		}
		if langCode != 0 {
			var rec struct {
				LangCode int `json:"lang_code"`
			}
			if json.Unmarshal(v, &rec) == nil && rec.LangCode != langCode {
				continue
			}
		}
		rs := []rune(st)
		end := l
		if end > len(rs) {
			end = len(rs)
		}
		counts[string(rs[:end])]++
	}
	return sortFacetGroups(counts)
}

func AuthorFacetGroups(tx *bolt.Tx, langCode int, chars string) []search.FacetGroup {
	return facetGroupKeys(tx, "authors", "authors_upper", langCode, chars)
}

func SeriesFacetGroups(tx *bolt.Tx, langCode int, chars string) []search.FacetGroup {
	return facetGroupKeys(tx, "series", "series_upper", langCode, chars)
}

func (s *Server) searchTypesFeed(w http.ResponseWriter, r *http.Request, terms string) {
	cfg := s.settings()
	esc := escSeg(terms)
	items := []struct {
		id    int
		title string
		link  string
		descr string
	}{
		{1, strSearchTitles, "/opds/v2/search/books/m/" + esc + "/", strSearchBookD},
		{2, strSearchAuthor, "/opds/v2/search/authors/m/" + esc + "/", strSearchAuthD},
		{3, strSearchSeries, "/opds/v2/search/series/m/" + esc + "/", strSearchSerD},
	}
	now := s.nowRFC3339()
	f := s.feedBase(r, "/opds/v2/search/"+escSeg(terms)+"/")
	f.Title = cfg.title
	for _, it := range items {
		e := navEntry(fmt.Sprintf("st:%d", it.id), it.title, it.link, it.descr, "text")
		e.Updated = now
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}

func (s *Server) searchBooksFeed(w http.ResponseWriter, r *http.Request, typ, terms string, page int) {
	cfg := s.settings()
	var books []store.Book
	s.st.View(func(tx *bolt.Tx) error {
		var (
			all []store.Book
			err error
		)
		kind, ok := search.ParseKind(typ)
		switch {
		case ok:
			all, err = search.SearchBooks(tx, kind, terms)
		case typ == "a":
			all, err = search.SearchBooksByAuthor(tx, terms)
		case typ == "s":
			all, err = search.SearchBooksBySeries(tx, terms)
		case typ == "g":
			all, err = search.SearchBooksByGenre(tx, terms)
		default:
			err = fmt.Errorf("unknown search type: %s", typ)
		}
		if err != nil {
			return err
		}
		for _, b := range all {
			if b.Avail != 0 {
				books = append(books, b)
			}
		}
		return nil
	})

	edition := books
	if cfg.doublesHide {
		items := dedupe.Collapse(books)
		edition = make([]store.Book, 0, len(items))
		for _, it := range items {
			edition = append(edition, it.Book)
		}
	}
	op := newPaginator(len(edition), 0, page, cfg.maxItems)
	selfPath := fmt.Sprintf("/opds/v2/search/books/%s/%s/%d/", typ, escSeg(terms), page)
	f := s.feedBase(r, selfPath)
	doublesLabel := strDoublesShow
	if cfg.doublesHide {
		doublesLabel = strDoublesHide
	}
	f.Title = fmt.Sprintf("%s | %s (%s)", cfg.title, strBooksFound, doublesLabel)

	ds := loadDeliverySettings(s.st)
	first, last := sliceBounds(len(edition), op.d1FirstPos, op.d1LastPos)
	if first < last {
		pageBooks := edition[first:last]
		s.st.View(func(tx *bolt.Tx) error {
			for _, b := range pageBooks {
				f.Entries = append(f.Entries, s.bookEntry(tx, b, ds))
			}
			return nil
		})
	}

	if op.hasPrevious {
		f.Prev = fmt.Sprintf("/opds/v2/search/books/%s/%s/%d/", typ, escSeg(terms), op.previousPageNumber)
	}
	if op.hasNext {
		f.Next = fmt.Sprintf("/opds/v2/search/books/%s/%s/%d/", typ, escSeg(terms), op.nextPageNumber)
	}
	s.renderFeed(w, f)
}

type authorHit struct {
	name string
	st   string
}

type seriesHit struct {
	ser string
	st  string
}

func (s *Server) searchAuthorsFeed(w http.ResponseWriter, r *http.Request, typ, terms string, page int) {
	cfg := s.settings()
	q := strings.ToUpper(terms)
	var hits []authorHit
	s.st.View(func(tx *bolt.Tx) error {
		kind, ok := search.ParseKind(typ)
		if !ok {
			return fmt.Errorf("unknown search type: %s", typ)
		}
		c := tx.Bucket([]byte("authors")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var rec store.AuthorRec
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			st := store.NameUpper(rec.Name)
			if searchMatch(kind, st, q) {
				hits = append(hits, authorHit{name: rec.Name, st: st})
			}
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].st != hits[j].st {
				return hits[i].st < hits[j].st
			}
			return hits[i].name < hits[j].name
		})
		return nil
	})

	op := newPaginator(len(hits), 0, page, cfg.maxItems)
	selfPath := fmt.Sprintf("/opds/v2/search/authors/%s/%s/%d/", typ, escSeg(terms), page)
	f := s.feedBase(r, selfPath)
	f.Title = fmt.Sprintf("%s | %s", cfg.title, strAuthorsFound)

	now := s.nowRFC3339()
	first, last := sliceBounds(len(hits), op.d1FirstPos, op.d1LastPos)
	if first < last {
		s.st.View(func(tx *bolt.Tx) error {
			for _, h := range hits[first:last] {
				count := search.CountLive(tx, "author_books", h.name)
				link := "/opds/v2/search/books/a/" + escSeg(h.name) + "/"
				e := navEntry("a:"+h.name, h.name, link, fmt.Sprintf(strBooksCount, count), "text")
				e.Updated = now
				f.Entries = append(f.Entries, e)
			}
			return nil
		})
	}

	if op.hasPrevious {
		f.Prev = fmt.Sprintf("/opds/v2/search/authors/%s/%s/%d/", typ, escSeg(terms), op.previousPageNumber)
	}
	if op.hasNext {
		f.Next = fmt.Sprintf("/opds/v2/search/authors/%s/%s/%d/", typ, escSeg(terms), op.nextPageNumber)
	}
	s.renderFeed(w, f)
}

func searchMatch(kind search.Kind, st, q string) bool {
	switch kind {
	case search.KindContains:
		return strings.Contains(st, q)
	case search.KindPrefix:
		return strings.HasPrefix(st, q)
	case search.KindExact:
		return st == q
	}
	return false
}

func (s *Server) searchSeriesFeed(w http.ResponseWriter, r *http.Request, typ, terms string, page int) {
	cfg := s.settings()
	q := strings.ToUpper(terms)
	var hits []seriesHit
	s.st.View(func(tx *bolt.Tx) error {
		if typ == "a" {
			seen := map[string]bool{}
			prefix := []byte(terms + "\x00")
			c := tx.Bucket([]byte("author_books")).Cursor()
			for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
				uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
				if err != nil {
					continue
				}
				b, ok := store.GetBook(tx, uid)
				if !ok || b.Avail == 0 {
					continue
				}
				for _, sr := range b.Series {
					if !seen[sr.Ser] {
						seen[sr.Ser] = true
						hits = append(hits, seriesHit{ser: sr.Ser, st: store.NameUpper(sr.Ser)})
					}
				}
			}
			sort.Slice(hits, func(i, j int) bool {
				if hits[i].st != hits[j].st {
					return hits[i].st < hits[j].st
				}
				return hits[i].ser < hits[j].ser
			})
			return nil
		}
		kind, ok := search.ParseKind(typ)
		if !ok {
			return fmt.Errorf("unknown search type: %s", typ)
		}
		c := tx.Bucket([]byte("series")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var rec store.SeriesRec
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			st := store.NameUpper(rec.Ser)
			if searchMatch(kind, st, q) {
				hits = append(hits, seriesHit{ser: rec.Ser, st: st})
			}
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].st != hits[j].st {
				return hits[i].st < hits[j].st
			}
			return hits[i].ser < hits[j].ser
		})
		return nil
	})

	op := newPaginator(len(hits), 0, page, cfg.maxItems)
	selfPath := fmt.Sprintf("/opds/v2/search/series/%s/%s/%d/", typ, escSeg(terms), page)
	f := s.feedBase(r, selfPath)
	f.Title = fmt.Sprintf("%s | %s", cfg.title, strSeriesFound)

	now := s.nowRFC3339()
	first, last := sliceBounds(len(hits), op.d1FirstPos, op.d1LastPos)
	if first < last {
		s.st.View(func(tx *bolt.Tx) error {
			for _, h := range hits[first:last] {
				count := search.CountLive(tx, "series_books", h.ser)
				link := "/opds/v2/search/books/s/" + escSeg(h.ser) + "/"
				e := navEntry("s:"+h.ser, h.ser, link, fmt.Sprintf(strBooksCount, count), "text")
				e.Updated = now
				f.Entries = append(f.Entries, e)
			}
			return nil
		})
	}

	if op.hasPrevious {
		f.Prev = fmt.Sprintf("/opds/v2/search/series/%s/%s/%d/", typ, escSeg(terms), op.previousPageNumber)
	}
	if op.hasNext {
		f.Next = fmt.Sprintf("/opds/v2/search/series/%s/%s/%d/", typ, escSeg(terms), op.nextPageNumber)
	}
	s.renderFeed(w, f)
}

func (s *Server) genresSections(w http.ResponseWriter, r *http.Request) {
	cfg := s.settings()
	type sectionAgg struct {
		name  string
		count int
	}
	var sections []sectionAgg
	s.st.View(func(tx *bolt.Tx) error {
		counts := map[string]int{}
		c := tx.Bucket([]byte("genres")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var rec store.GenreRec
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			if rec.Section == "" {
				continue
			}
			n := search.CountLive(tx, "genre_books", string(k))
			if n > 0 {
				counts[rec.Section] += n
			}
		}
		for name, n := range counts {
			sections = append(sections, sectionAgg{name: name, count: n})
		}
		sort.Slice(sections, func(i, j int) bool { return sections[i].name < sections[j].name })
		return nil
	})

	now := s.nowRFC3339()
	f := s.feedBase(r, "/opds/v2/genres/")
	f.Title = fmt.Sprintf("%s | %s", cfg.title, fmt.Sprintf(strSelectGenres, strSection))
	for _, sec := range sections {
		link := "/opds/v2/genres/" + escSeg(sec.name) + "/"
		e := navEntry(link, sec.name, link, fmt.Sprintf(strFoundBooks, sec.count), "text")
		e.Updated = now
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}

func (s *Server) genresSubsections(w http.ResponseWriter, r *http.Request, section string) {
	cfg := s.settings()
	type subAgg struct {
		slug  string
		name  string
		count int
	}
	var subs []subAgg
	s.st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("genres")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var rec store.GenreRec
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			if rec.Section == "" || rec.Section != section {
				continue
			}
			n := search.CountLive(tx, "genre_books", string(k))
			if n <= 0 {
				continue
			}
			name := rec.Subsection
			if name == "" {
				name = rec.Genre
			}
			subs = append(subs, subAgg{slug: string(k), name: name, count: n})
		}
		sort.Slice(subs, func(i, j int) bool { return subs[i].name < subs[j].name })
		return nil
	})

	now := s.nowRFC3339()
	f := s.feedBase(r, "/opds/v2/genres/"+escSeg(section)+"/")
	f.Title = fmt.Sprintf("%s | %s", cfg.title, fmt.Sprintf(strSelectGenres, strSubsection))
	for _, sub := range subs {
		link := "/opds/v2/search/books/g/" + escSeg(sub.slug) + "/"
		e := navEntry(link, sub.name, link, fmt.Sprintf(strFoundBooks, sub.count), "text")
		e.Updated = now
		f.Entries = append(f.Entries, e)
	}
	s.renderFeed(w, f)
}
