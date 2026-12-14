package opds

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/search"
	"gosopds/internal/store"
	"gosopds/internal/version"
)

type genLink struct {
	Rel   string `xml:"rel,attr"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr"`
	Title string `xml:"title,attr"`
}

type genEntry struct {
	ID      string    `xml:"id"`
	Title   string    `xml:"title"`
	Updated string    `xml:"updated"`
	Link    []genLink `xml:"link"`
	Content string    `xml:"content"`
	Author  []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Category []struct {
		Term string `xml:"term,attr"`
	} `xml:"category"`
}

type genFeed struct {
	XMLName xml.Name   `xml:"feed"`
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Link    []genLink  `xml:"link"`
	Entry   []genEntry `xml:"entry"`
}

func seedStore(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "opds.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	type seedBook struct {
		uid     uint64
		title   string
		auth    string
		genre   string
		series  string
		serNo   int
		catalog string
		avail   int
		lang    int
	}
	books := []seedBook{
		{1, "Мастер и Маргарита", "Булгаков М", "classic", "Мир Тьмы", 2, "Lib", 2, 1},
		{2, "Война и мир", "Толстой Л", "classic", "", 0, "Lib", 2, 1},
		{3, "Марс", "Брэдбери Р", "", "", 0, "Lib/Sub", 2, 1},
		{4, "Дубликат", "Толстой Л", "", "", 0, "Lib", 0, 1},
		{5, "Harry Potter", "Rowling J", "fantasy", "Harry Potter", 1, "Lib", 2, 2},
	}

	err = st.Update(func(tx *bolt.Tx) error {
		if err := store.EnsureCatalogPath(tx, ".", 0, 0, false); err != nil {
			return err
		}
		if err := store.EnsureCatalogPath(tx, "Lib", 0, 0, false); err != nil {
			return err
		}
		if err := store.EnsureCatalogPath(tx, "Lib/Sub", 0, 0, false); err != nil {
			return err
		}
		genres := map[string]store.GenreRec{
			"classic": {Genre: "classic", Section: "Художественная", Subsection: "Классика"},
			"fantasy": {Genre: "fantasy", Section: "Художественная", Subsection: "Фэнтези"},
		}
		for slug, rec := range genres {
			raw, _ := json.Marshal(rec)
			if err := tx.Bucket([]byte("genres")).Put([]byte(slug), raw); err != nil {
				return err
			}
		}
		authors := map[string]int{"Булгаков М": 1, "Толстой Л": 1, "Брэдбери Р": 1, "Rowling J": 2}
		for name, lc := range authors {
			raw, _ := json.Marshal(store.AuthorRec{Name: name, LangCode: lc})
			if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
				return err
			}
		}
		series := map[string]int{"Мир Тьмы": 1, "Harry Potter": 2}
		for ser, lc := range series {
			raw, _ := json.Marshal(store.SeriesRec{Ser: ser, LangCode: lc})
			if err := tx.Bucket([]byte("series")).Put([]byte(ser), raw); err != nil {
				return err
			}
		}
		for _, sb := range books {
			b := store.Book{
				UID:          sb.uid,
				Filename:     fmt.Sprintf("book%d.fb2", sb.uid),
				Path:         sb.catalog + fmt.Sprintf("/book%d.fb2", sb.uid),
				Catalog:      sb.catalog,
				Ext:          "fb2",
				Title:        sb.title,
				Docdate:      "2020-01-01",
				LangCode:     sb.lang,
				Filesize:     1500,
				CatType:      store.CatInp,
				Avail:        sb.avail,
				Registerdate: "2026-01-01T00:00:00Z",
			}
			if sb.auth != "" {
				b.Authors = []string{sb.auth}
			}
			if sb.genre != "" {
				b.Genres = []string{sb.genre}
			}
			if sb.series != "" {
				b.Series = []store.SeriesRef{{Ser: sb.series, No: sb.serNo}}
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(sb.uid))
			if err := tx.Bucket([]byte("cat_books")).Put([]byte(sb.catalog+"\x00"+uidKey), []byte{}); err != nil {
				return err
			}
			if sb.auth != "" {
				if err := tx.Bucket([]byte("author_books")).Put([]byte(sb.auth+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "A:"+sb.auth); err != nil {
					return err
				}
			}
			if sb.genre != "" {
				if err := tx.Bucket([]byte("genre_books")).Put([]byte(sb.genre+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "G:"+sb.genre); err != nil {
					return err
				}
			}
			if sb.series != "" {
				if err := tx.Bucket([]byte("series_books")).Put([]byte(sb.series+"\x00"+uidKey), []byte(fmt.Sprintf("%d", sb.serNo))); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "S:"+sb.series); err != nil {
					return err
				}
			}
			if sb.avail != 0 {
				if err := search.IndexBook(tx, sb.uid, sb.title, b.Docdate, b.Avail); err != nil {
					return err
				}
			}
		}
		counters := map[string]int64{
			"allcatalogs": 2, "allbooks": 4, "allauthors": 4, "allgenres": 2, "allseries": 2,
		}
		for name, v := range counters {
			if err := store.PutCounter(tx, name, v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	setSetting(t, st, "GOSOPDS_AUTH", "false")

	cfg := config.Config{DataDir: t.TempDir(), RootLib: t.TempDir(), TempDir: t.TempDir()}
	cv := covers.NewCache(st, cfg)
	return st, NewServer(st, cv, cfg)
}

func newMux(srv *Server) *http.ServeMux {
	mux := http.NewServeMux()
	srv.Register(mux)
	return mux
}

func doGet(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

func mustFeed(t *testing.T, w *httptest.ResponseRecorder) genFeed {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	ct := w.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/atom+xml") {
		t.Fatalf("content-type = %q", ct)
	}
	var f genFeed
	if err := xml.Unmarshal(w.Body.Bytes(), &f); err != nil {
		t.Fatalf("xml: %v\n%s", err, w.Body.String())
	}
	return f
}

func entryByID(f genFeed, id string) genEntry {
	for _, e := range f.Entry {
		if e.ID == id {
			return e
		}
	}
	return genEntry{}
}

func TestLegacyRedirect(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/opds")
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/opds/v2/" {
		t.Fatalf("got %d %q", w.Code, w.Header().Get("Location"))
	}
	w = doGet(t, srv, "/opds/books/1/")
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/opds/v2/books/1/" {
		t.Fatalf("got %d %q", w.Code, w.Header().Get("Location"))
	}
	w = doGet(t, srv, "/opds/")
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/opds/v2/" {
		t.Fatalf("got %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestWellKnown(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/.well-known/opds")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/opds+json") {
		t.Fatalf("content-type = %q", ct)
	}
	var doc struct {
		Metadata struct {
			Title string `json:"title"`
		} `json:"metadata"`
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"links"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.Title != "HomeLib" {
		t.Fatalf("title = %q", doc.Metadata.Title)
	}
	rels := map[string]bool{}
	for _, l := range doc.Links {
		rels[l.Rel] = true
	}
	for _, want := range []string{"self", "start", "search"} {
		if !rels[want] {
			t.Fatalf("missing rel %q in %v", want, doc.Links)
		}
	}
}

func TestMainFeed(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/"))
	if f.ID != "http://example.com/opds/v2/" {
		t.Fatalf("feed id = %q", f.ID)
	}
	if len(f.Entry) != 5 {
		t.Fatalf("entries = %d", len(f.Entry))
	}
	e1 := entryByID(f, "m:1")
	if e1.Title != "By catalogs" {
		t.Fatalf("m:1 title = %q", e1.Title)
	}
	if !strings.Contains(e1.Content, "Catalogs: 2, books: 4.") {
		t.Fatalf("m:1 content = %q", e1.Content)
	}
	e3 := entryByID(f, "m:3")
	if e3.Title != "By titles" || !strings.Contains(e3.Content, "Books: 4.") {
		t.Fatalf("m:3 = %+v", e3)
	}
	for _, e := range f.Entry {
		if e.Updated == "" {
			t.Fatalf("entry %s missing updated", e.ID)
		}
	}
}

func TestCatalogsFeed(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/catalogs/%2E/"))
	if f.Title != "HomeLib | By catalogs" {
		t.Fatalf("title = %q", f.Title)
	}
	if len(f.Entry) != 1 {
		t.Fatalf("root entries = %d", len(f.Entry))
	}
	ec := entryByID(f, "c:Lib")
	if ec.Title != "Lib" {
		t.Fatalf("c:Lib title = %q", ec.Title)
	}
	if len(ec.Link) == 0 || ec.Link[0].Href != "/opds/v2/catalogs/Lib/" {
		t.Fatalf("c:Lib links = %+v", ec.Link)
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/catalogs/Lib/"))
	if f.Title != "HomeLib | By catalogs | Lib" {
		t.Fatalf("title = %q", f.Title)
	}
	if len(f.Entry) != 4 {
		t.Fatalf("Lib entries = %d (want 1 catalog + 3 books)", len(f.Entry))
	}
	if entryByID(f, "c:Lib/Sub").Title != "Sub" {
		t.Fatalf("missing c:Lib/Sub")
	}
	eb := entryByID(f, "b:1")
	if eb.Title != "Мастер и Маргарита" {
		t.Fatalf("b:1 title = %q", eb.Title)
	}
	if !strings.Contains(eb.Content, "<b> Book name: </b>Мастер и Маргарита") {
		t.Fatalf("b:1 content = %q", eb.Content)
	}
	if !strings.Contains(eb.Content, "<b>Authors: </b>Булгаков М") {
		t.Fatalf("b:1 content authors = %q", eb.Content)
	}
	if !strings.Contains(eb.Content, "<b>Series: </b>Мир Тьмы") || !strings.Contains(eb.Content, "<b>No in Series: </b>2") {
		t.Fatalf("b:1 content series = %q", eb.Content)
	}
	if len(eb.Author) != 1 || eb.Author[0].Name != "Булгаков М" {
		t.Fatalf("b:1 author = %+v", eb.Author)
	}
	if len(eb.Category) != 1 || eb.Category[0].Term != "Классика" {
		t.Fatalf("b:1 category = %+v", eb.Category)
	}
	var acq0, acq1, convEpub, convEPUB3, convKFX string
	for _, l := range eb.Link {
		if l.Rel == relAcqOpenAccess && l.Href == "/opds/v2/download/1/0/" {
			acq0 = l.Type
		}
		if l.Rel == relAcqOpenAccess && l.Href == "/opds/v2/download/1/1/" {
			acq1 = l.Type
		}
		if l.Href == "/opds/v2/convert/1/epub/" {
			convEpub = l.Type
		}
		if l.Href == "/opds/v2/convert/1/epub3/" {
			convEPUB3 = l.Type
		}
		if l.Href == "/opds/v2/convert/1/kfx/" {
			convKFX = l.Type
		}
	}
	if convEpub != mimeEPUB || convEPUB3 != mimeEPUB || convKFX != mimeKFX {
		t.Fatalf("convert links = %q / %q / %q", convEpub, convEPUB3, convKFX)
	}
	if acq0 != "application/fb2+xml" || acq1 != "application/fb2+zip" {
		t.Fatalf("acquisition links = %q / %q", acq0, acq1)
	}
	if entryByID(f, "b:4").ID != "" {
		t.Fatalf("unavailable book b:4 must not be listed")
	}
}

func TestCatalogsFeedRootPagedURL(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/catalogs/%2E/1/"))
	if f.Title != "HomeLib | By catalogs" {
		t.Fatalf("title = %q", f.Title)
	}
	if len(f.Entry) != 1 {
		t.Fatalf("root entries = %d", len(f.Entry))
	}
	var self string
	for _, l := range f.Link {
		if l.Rel == "self" {
			self = l.Href
		}
	}
	if self != "/opds/v2/catalogs/%2E/1/" {
		t.Fatalf("self = %q", self)
	}
}

func TestBooksFacet(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/books/"))
	if len(f.Entry) != 5 {
		t.Fatalf("lang entries = %d", len(f.Entry))
	}
	if entryByID(f, "l:1").Title != "Cyrillic" {
		t.Fatalf("l:1 = %+v", entryByID(f, "l:1"))
	}
	if entryByID(f, "l:0").Title != "Show all" {
		t.Fatalf("l:0 title = %+v", entryByID(f, "l:0"))
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/books/1/"))
	if len(f.Entry) != 2 {
		t.Fatalf("facet entries = %d", len(f.Entry))
	}
	e := f.Entry[0]
	if e.Title != "В" || !strings.Contains(e.Content, "Found: 1 books") {
		t.Fatalf("first group = %+v", e)
	}
	if e.ID != e.Link[0].Href {
		t.Fatalf("facet guid must equal link: %q vs %q", e.ID, e.Link[0].Href)
	}
	if !strings.HasPrefix(e.Link[0].Href, "/opds/v2/search/books/b/") {
		t.Fatalf("facet link = %q", e.Link[0].Href)
	}
	e = f.Entry[1]
	if e.Title != "М" || !strings.Contains(e.Content, "Found: 2 books") {
		t.Fatalf("second group = %+v", e)
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/books/2/"))
	if len(f.Entry) != 1 || f.Entry[0].Title != "H" {
		t.Fatalf("latin facet = %+v", f.Entry)
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/books/0/"))
	if len(f.Entry) != 3 {
		t.Fatalf("all-lang facet entries = %d", len(f.Entry))
	}
}

func TestFacetDrillDown(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: "1", UpdateTime: "2026-01-01T00:00:00Z"})
		return tx.Bucket([]byte("settings")).Put([]byte("GOSOPDS_SPLITITEMS"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/books/1/"))
	var mGroup genEntry
	for _, e := range f.Entry {
		if e.Title == "М" {
			mGroup = e
		}
	}
	if mGroup.ID == "" {
		t.Fatal("no М group")
	}
	if !strings.Contains(mGroup.Link[0].Href, "/opds/v2/books/1/") || strings.Contains(mGroup.Link[0].Href, "search") {
		t.Fatalf("expected drill link, got %q", mGroup.Link[0].Href)
	}
}

func TestAuthorsFacetAndSearch(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/authors/1/"))
	if len(f.Entry) != 2 {
		t.Fatalf("author facet entries = %d", len(f.Entry))
	}
	if f.Entry[0].Title != "Б" || !strings.Contains(f.Entry[0].Content, "Found: 2 authors") {
		t.Fatalf("author facet = %+v", f.Entry[0])
	}
	if f.Entry[1].Title != "Т" {
		t.Fatalf("author facet = %+v", f.Entry[1])
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/authors/m/толстой/"))
	if len(f.Entry) != 1 {
		t.Fatalf("author search entries = %d", len(f.Entry))
	}
	e := f.Entry[0]
	if e.ID != "a:Толстой Л" || e.Title != "Толстой Л" {
		t.Fatalf("author entry = %+v", e)
	}
	if !strings.Contains(e.Content, "Books count: 1") {
		t.Fatalf("author count = %q", e.Content)
	}
	if e.Link[0].Href != "/opds/v2/search/books/a/%D0%A2%D0%BE%D0%BB%D1%81%D1%82%D0%BE%D0%B9+%D0%9B/" &&
		!strings.HasPrefix(e.Link[0].Href, "/opds/v2/search/books/a/") {
		t.Fatalf("author link = %q", e.Link[0].Href)
	}
}

func TestSeriesFacetAndSearch(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/series/0/"))
	if len(f.Entry) != 2 {
		t.Fatalf("series facet entries = %d", len(f.Entry))
	}
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/series/m/мир/"))
	if len(f.Entry) != 1 || f.Entry[0].Title != "Мир Тьмы" {
		t.Fatalf("series search = %+v", f.Entry)
	}
	if f.Entry[0].ID != "s:Мир Тьмы" {
		t.Fatalf("series guid = %q", f.Entry[0].ID)
	}
	if !strings.Contains(f.Entry[0].Content, "Books count: 1") {
		t.Fatalf("series count = %q", f.Entry[0].Content)
	}
}

func TestGenres(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/genres/"))
	if len(f.Entry) != 1 {
		t.Fatalf("sections = %d", len(f.Entry))
	}
	sec := f.Entry[0]
	if sec.Title != "Художественная" || !strings.Contains(sec.Content, "Found: 3 books") {
		t.Fatalf("section = %+v", sec)
	}
	if !strings.HasPrefix(sec.Link[0].Href, "/opds/v2/genres/") {
		t.Fatalf("section link = %q", sec.Link[0].Href)
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/genres/%D0%A5%D1%83%D0%B4%D0%BE%D0%B6%D0%B5%D1%81%D1%82%D0%B2%D0%B5%D0%BD%D0%BD%D0%B0%D1%8F/"))
	if len(f.Entry) != 2 {
		t.Fatalf("subsections = %d", len(f.Entry))
	}
	if f.Entry[0].Title != "Классика" || f.Entry[1].Title != "Фэнтези" {
		t.Fatalf("subsections = %+v", f.Entry)
	}
	if !strings.HasPrefix(f.Entry[0].Link[0].Href, "/opds/v2/search/books/g/classic/") {
		t.Fatalf("subsection link = %q", f.Entry[0].Link[0].Href)
	}
}

func TestSearchBooks(t *testing.T) {
	_, srv := seedStore(t)
	cases := []struct {
		path string
		uid  string
	}{
		{"/opds/v2/search/books/m/маргарита/", "b:1"},
		{"/opds/v2/search/books/b/война/", "b:2"},
		{"/opds/v2/search/books/e/марс/", "b:3"},
		{"/opds/v2/search/books/a/Булгаков%20М/", "b:1"},
		{"/opds/v2/search/books/s/Harry%20Potter/", "b:5"},
		{"/opds/v2/search/books/g/classic/", "b:2"},
	}
	for _, c := range cases {
		f := mustFeed(t, doGet(t, srv, c.path))
		if entryByID(f, c.uid).ID == "" {
			t.Fatalf("%s: missing %s (entries: %+v)", c.path, c.uid, f.Entry)
		}
		for _, e := range f.Entry {
			if e.ID == "b:4" {
				t.Fatalf("%s: unavailable book listed", c.path)
			}
		}
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if len(f.Entry) != 2 {
		t.Fatalf("genre search entries = %d", len(f.Entry))
	}
}

func TestSearchTypes(t *testing.T) {
	_, srv := seedStore(t)
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/тест/"))
	if len(f.Entry) != 3 {
		t.Fatalf("search types = %d", len(f.Entry))
	}
	e1 := entryByID(f, "st:1")
	if e1.Title != "Search by titles" {
		t.Fatalf("st:1 = %+v", e1)
	}
	if !strings.HasPrefix(e1.Link[0].Href, "/opds/v2/search/books/m/") {
		t.Fatalf("st:1 link = %q", e1.Link[0].Href)
	}
	e2 := entryByID(f, "st:2")
	if !strings.HasPrefix(e2.Link[0].Href, "/opds/v2/search/authors/m/") {
		t.Fatalf("st:2 link = %q", e2.Link[0].Href)
	}
}

func TestSearchPagination(t *testing.T) {
	st, srv := seedStore(t)
	setSetting(t, st, "GOSOPDS_MAXITEMS", "2")
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if len(f.Entry) != 2 {
		t.Fatalf("page1 entries = %d", len(f.Entry))
	}
	var next, prev string
	for _, l := range f.Link {
		if l.Rel == "next" {
			next = l.Href
		}
		if l.Rel == "prev" {
			prev = l.Href
		}
	}
	// count == maxItems must be exactly one page: no link to a phantom page.
	if next != "" || prev != "" {
		t.Fatalf("page1 links next=%q prev=%q, want both empty", next, prev)
	}
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/2/"))
	// A direct request past the last page clamps to the last item and has no next.
	if len(f.Entry) != 1 {
		t.Fatalf("page2 entries = %d (want 1, clamped last item)", len(f.Entry))
	}
	var next2 string
	for _, l := range f.Link {
		if l.Rel == "next" {
			next2 = l.Href
		}
	}
	if next2 != "" {
		t.Fatalf("page2 must not have next, got %q", next2)
	}
}

func TestSearchPaginationMultiPage(t *testing.T) {
	st, srv := seedStore(t)
	setSetting(t, st, "GOSOPDS_MAXITEMS", "2")
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{
			UID:          7,
			Filename:     "book7.fb2",
			Path:         "Lib/book7.fb2",
			Catalog:      "Lib",
			Ext:          "fb2",
			Title:        "Преступление и наказание",
			Docdate:      "2020-01-01",
			LangCode:     1,
			Filesize:     1500,
			CatType:      store.CatInp,
			Avail:        2,
			Registerdate: "2026-01-01T00:00:00Z",
			Genres:       []string{"classic"},
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(7))
		if err := tx.Bucket([]byte("genre_books")).Put([]byte("classic\x00"+uidKey), []byte{}); err != nil {
			return err
		}
		return store.IncLookup(tx, "G:classic")
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if len(f.Entry) != 2 {
		t.Fatalf("page1 entries = %d", len(f.Entry))
	}
	var next, prev string
	for _, l := range f.Link {
		if l.Rel == "next" {
			next = l.Href
		}
		if l.Rel == "prev" {
			prev = l.Href
		}
	}
	if prev != "" {
		t.Fatalf("page1 prev = %q, want empty", prev)
	}
	if !strings.HasSuffix(next, "/2/") {
		t.Fatalf("page1 next = %q, want .../2/", next)
	}
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/2/"))
	if len(f.Entry) != 1 || f.Entry[0].Title != "Преступление и наказание" {
		t.Fatalf("page2 entries = %+v, want only the 3rd book", f.Entry)
	}
	var next2, prev2 string
	for _, l := range f.Link {
		if l.Rel == "next" {
			next2 = l.Href
		}
		if l.Rel == "prev" {
			prev2 = l.Href
		}
	}
	if next2 != "" {
		t.Fatalf("page2 must not have next, got %q", next2)
	}
	if !strings.HasSuffix(prev2, "/1/") {
		t.Fatalf("page2 prev = %q, want .../1/", prev2)
	}
}

func TestBookContentEscapesHTML(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{
			UID:          8,
			Filename:     "evil<script>.fb2",
			Path:         "Lib/evil.fb2",
			Catalog:      "Lib",
			Ext:          "fb2",
			Title:        "Тест <script>alert(1)</script>",
			Docdate:      "2020-01-01",
			LangCode:     1,
			Filesize:     1500,
			CatType:      store.CatInp,
			Avail:        2,
			Registerdate: "2026-01-01T00:00:00Z",
			Authors:      []string{"Жертва <img src=x onerror=alert(2)>"},
			Genres:       []string{"evil"},
			Series:       []store.SeriesRef{{Ser: "Серия <b>5</b>", No: 3}},
			Annotation:   "<script>alert(3)</script>Аннотация",
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(8))
		if err := tx.Bucket([]byte("genre_books")).Put([]byte("evil\x00"+uidKey), []byte{}); err != nil {
			return err
		}
		return store.IncLookup(tx, "G:evil")
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/evil/"))
	e := entryByID(f, "b:8")
	if e.ID == "" {
		t.Fatalf("book b:8 missing from feed: %+v", f.Entry)
	}
	for _, raw := range []string{"<script>", "<img", "<b>5</b>"} {
		if strings.Contains(e.Content, raw) {
			t.Errorf("content contains raw %q: %q", raw, e.Content)
		}
	}
	for _, esc := range []string{
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"&lt;img src=x onerror=alert(2)&gt;",
		"Серия &lt;b&gt;5&lt;/b&gt;",
		"evil&lt;script&gt;.fb2",
		"&lt;script&gt;alert(3)&lt;/script&gt;Аннотация",
	} {
		if !strings.Contains(e.Content, esc) {
			t.Errorf("content missing escaped %q: %q", esc, e.Content)
		}
	}
}

func TestSearchBooksDedupe(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{
			UID: 6, Filename: "book6.fb2", Path: "Lib/book6.fb2", Catalog: "Lib",
			Ext: "fb2", Title: "Война и мир", Docdate: "2020-01-01", LangCode: 1,
			Filesize: 1500, CatType: store.CatInp, Avail: 2, Registerdate: "2026-01-01T00:00:00Z",
			Authors: []string{"Толстой Л"}, Genres: []string{"classic"},
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(b.UID))
		if err := tx.Bucket([]byte("cat_books")).Put([]byte("Lib\x00"+uidKey), []byte{}); err != nil {
			return err
		}
		if err := tx.Bucket([]byte("genre_books")).Put([]byte("classic\x00"+uidKey), []byte{}); err != nil {
			return err
		}
		return search.IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail)
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if !strings.Contains(f.Title, strDoublesHide) {
		t.Fatalf("title = %q, want %q", f.Title, strDoublesHide)
	}
	if len(f.Entry) != 2 {
		t.Fatalf("entries = %d, want 2 (the duplicate folded in)", len(f.Entry))
	}
	setSetting(t, st, "GOSOPDS_MAXITEMS", "1")
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if len(f.Entry) != 1 || f.Entry[0].ID != "b:2" {
		t.Fatalf("page1 = %+v, want only b:2", f.Entry)
	}
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/2/"))
	if len(f.Entry) != 1 || f.Entry[0].ID != "b:1" {
		t.Fatalf("page2 = %+v, want only b:1 (no duplicate across pages)", f.Entry)
	}
	setSetting(t, st, "GOSOPDS_DOUBLES_HIDE", "false")
	setSetting(t, st, "GOSOPDS_MAXITEMS", "60")
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/books/g/classic/"))
	if !strings.Contains(f.Title, strDoublesShow) {
		t.Fatalf("title = %q, want %q", f.Title, strDoublesShow)
	}
	if len(f.Entry) != 3 {
		t.Fatalf("entries = %d, want 3 with doubles hide off", len(f.Entry))
	}
	if entryByID(f, "b:6").Title == "" {
		t.Fatal("duplicate copy missing with doubles hide off")
	}
}

func TestHandlerBypassesMuxPathCleaning(t *testing.T) {
	_, srv := seedStore(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv.Register(mux)
	h := srv.Handler(mux)
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := get("/opds/v2/catalogs/%2E/1/")
	if w.Code != http.StatusOK {
		t.Fatalf("root catalog %%2E page 1: code=%d body=%s", w.Code, w.Body.String())
	}
	mustFeed(t, w)
	if !strings.Contains(w.Body.String(), "Lib") {
		t.Errorf("root catalog feed missing child link Lib")
	}
	if w = get("/opds/v2/catalogs/%2E/"); w.Code != http.StatusOK {
		t.Fatalf("root catalog %%2E: code=%d", w.Code)
	}
	if w = get("/opds/v2/catalogs/Lib/1/"); w.Code != http.StatusOK {
		t.Fatalf("Lib catalog: code=%d", w.Code)
	}
	if w = get("/opds/v2/catalogs/Lib%2FSub/1/"); w.Code != http.StatusOK {
		t.Fatalf("Lib/Sub catalog: code=%d", w.Code)
	}
	if w = get("/healthz"); w.Code != http.StatusOK {
		t.Errorf("mux passthrough: code=%d", w.Code)
	}
	if w = get("/opds/v2/books/0/"); w.Code != http.StatusOK {
		t.Errorf("books facet root: code=%d", w.Code)
	}
}

func kosmosNames() []string {
	var names []string
	for _, base := range []string{"космос1", "космос2", "космос3", "космос4", "космос5", "космос6", "космос7"} {
		names = append(names, strings.ToUpper(base), base)
	}
	return names
}

func TestSearchAuthorsFeedTieOrder(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, name := range kosmosNames() {
			raw, err := json.Marshal(store.AuthorRec{Name: name, LangCode: 1})
			if err != nil {
				return err
			}
			if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/authors/m/космос/"))
	want := kosmosNames()
	if len(f.Entry) != len(want) {
		t.Fatalf("entries = %d, want %d", len(f.Entry), len(want))
	}
	for i := range want {
		if f.Entry[i].Title != want[i] {
			t.Errorf("entry %d = %q, want %q", i, f.Entry[i].Title, want[i])
		}
	}
}

func TestSearchSeriesFeedTieOrder(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, name := range kosmosNames() {
			raw, err := json.Marshal(store.SeriesRec{Ser: name, LangCode: 1})
			if err != nil {
				return err
			}
			if err := tx.Bucket([]byte("series")).Put([]byte(name), raw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/series/m/космос/"))
	want := kosmosNames()
	if len(f.Entry) != len(want) {
		t.Fatalf("entries = %d, want %d", len(f.Entry), len(want))
	}
	for i := range want {
		if f.Entry[i].Title != want[i] {
			t.Errorf("entry %d = %q, want %q", i, f.Entry[i].Title, want[i])
		}
	}
}

func TestSearchSeriesByAuthorFeedTieOrder(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for i, ser := range []string{"йодль", "ЙОДЛЬ"} {
			uid := uint64(21 + i)
			b := store.Book{UID: uid, Title: fmt.Sprintf("Книга %d", uid), Catalog: "Lib", Avail: 2,
				Authors: []string{"ТестТ"}, Series: []store.SeriesRef{{Ser: ser, No: 1}}}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(uid))
			if err := tx.Bucket([]byte("author_books")).Put([]byte("ТестТ\x00"+uidKey), []byte{}); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(store.AuthorRec{Name: "ТестТ", LangCode: 1})
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("authors")).Put([]byte("ТестТ"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/series/a/ТестТ/"))
	want := []string{"ЙОДЛЬ", "йодль"}
	if len(f.Entry) != len(want) {
		t.Fatalf("entries = %d, want %d", len(f.Entry), len(want))
	}
	for i := range want {
		if f.Entry[i].Title != want[i] {
			t.Errorf("entry %d = %q, want %q", i, f.Entry[i].Title, want[i])
		}
	}
}

func TestSearchSeriesFeedSkipsUnavailable(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: 31, Title: "Книга 31", Catalog: "Lib", Avail: 0,
			Authors: []string{"Призрак-Т"}, Series: []store.SeriesRef{{Ser: "Мёртвые души", No: 1}}}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(31))
		return tx.Bucket([]byte("author_books")).Put([]byte("Призрак-Т\x00"+uidKey), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/series/a/Призрак-Т/"))
	if len(f.Entry) != 0 {
		t.Fatalf("entries = %d, want 0 (all books unavailable): %+v", len(f.Entry), f.Entry)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: 32, Title: "Книга 32", Catalog: "Lib", Avail: 2,
			Authors: []string{"Призрак-Т"}, Series: []store.SeriesRef{{Ser: "Мёртвые души", No: 2}}}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(32))
		return tx.Bucket([]byte("author_books")).Put([]byte("Призрак-Т\x00"+uidKey), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	f = mustFeed(t, doGet(t, srv, "/opds/v2/search/series/a/Призрак-Т/"))
	if len(f.Entry) != 1 || f.Entry[0].Title != "Мёртвые души" {
		t.Fatalf("entries = %+v, want 1x Мёртвые души", f.Entry)
	}
}

func TestSearchSeriesFeedIDPrefix(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		raw, err := json.Marshal(store.SeriesRec{Ser: "Космос", LangCode: 1})
		if err != nil {
			return err
		}
		if err := tx.Bucket([]byte("series")).Put([]byte("Космос"), raw); err != nil {
			return err
		}
		araw, err := json.Marshal(store.AuthorRec{Name: "Космос", LangCode: 1})
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("authors")).Put([]byte("Космос"), araw)
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/search/series/m/космос/"))
	if len(f.Entry) != 1 {
		t.Fatalf("series entries = %d, want 1", len(f.Entry))
	}
	if f.Entry[0].ID != "s:Космос" {
		t.Fatalf("series entry ID = %q, want s:Космос", f.Entry[0].ID)
	}
	af := mustFeed(t, doGet(t, srv, "/opds/v2/search/authors/m/космос/"))
	if len(af.Entry) != 1 {
		t.Fatalf("author entries = %d, want 1", len(af.Entry))
	}
	if af.Entry[0].ID != "a:Космос" {
		t.Fatalf("author entry ID = %q, want a:Космос", af.Entry[0].ID)
	}
}

func TestGenresSectionsSkipDeletedOnly(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.GenreRec{Genre: "trash", Section: "Мусор", Subsection: "trash"})
		if err := tx.Bucket([]byte("genres")).Put([]byte("trash"), raw); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(4))
		return tx.Bucket([]byte("genre_books")).Put([]byte("trash\x00"+uidKey), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeed(t, doGet(t, srv, "/opds/v2/genres/"))
	for _, e := range f.Entry {
		if e.Title == "Мусор" {
			t.Fatalf("deleted-only genre section must not appear: %+v", e)
		}
	}
}

func TestLoadSettingsAppliesAllKeys(t *testing.T) {
	st, _ := seedStore(t)
	setSetting(t, st, "GOSOPDS_TITLE", "My Library")
	setSetting(t, st, "GOSOPDS_SUBTITLE", "My Subtitle")
	setSetting(t, st, "GOSOPDS_ICON", "/static/custom.ico")
	setSetting(t, st, "GOSOPDS_MAXITEMS", "7")
	setSetting(t, st, "GOSOPDS_SPLITITEMS", "11")
	setSetting(t, st, "GOSOPDS_DOUBLES_HIDE", "false")
	s := loadSettings(st)
	if s.title != "My Library" || s.subtitle != "My Subtitle" || s.icon != "/static/custom.ico" {
		t.Fatalf("strings: %+v", s)
	}
	if s.maxItems != 7 || s.splitItems != 11 || s.doublesHide {
		t.Fatalf("numbers: %+v", s)
	}

	setSetting(t, st, "GOSOPDS_MAXITEMS", "0")
	setSetting(t, st, "GOSOPDS_SPLITITEMS", "-5")
	setSetting(t, st, "GOSOPDS_DOUBLES_HIDE", "true")
	s2 := loadSettings(st)
	def := defaultSettings()
	if s2.maxItems != def.maxItems || s2.splitItems != def.splitItems || !s2.doublesHide {
		t.Fatalf("defaults not kept for invalid values: %+v", s2)
	}
	if s2.title != "My Library" || s2.subtitle != "My Subtitle" {
		t.Fatalf("valid values lost: %+v", s2)
	}
}

func TestFeedVersionFromVersionPackage(t *testing.T) {
	if !strings.Contains(defaultSettings().subtitle, version.Value) {
		t.Fatalf("subtitle %q does not use version package value %q", defaultSettings().subtitle, version.Value)
	}
	st, _ := seedStore(t)
	setSetting(t, st, "GOSOPDS_SUBTITLE", "")
	if !strings.Contains(loadSettings(st).subtitle, version.Value) {
		t.Fatal("empty GOSOPDS_SUBTITLE must fall back to version-derived default")
	}
}
