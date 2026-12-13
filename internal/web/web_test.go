package web

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/search"
	"gosopds/internal/store"
	"gosopds/internal/version"
)

const fb2WithAnnotation = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
<description><title-info><annotation>Тестовая аннотация книги.</annotation></title-info></description>
<body><body/></body>
</FictionBook>
`

func seedStore(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	rootLib := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(filepath.Join(rootLib, "Lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootLib, "Lib", "book7.fb2"), []byte(fb2WithAnnotation), 0o644); err != nil {
		t.Fatal(err)
	}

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
		{6, "Война и мир", "Толстой Л", "", "", 0, "Lib", 2, 1},
		{7, "Аннотация", "Тест Т", "", "", 0, "Lib", 2, 1},
	}

	err = st.Update(func(tx *bolt.Tx) error {
		for _, p := range []string{".", "Lib", "Lib/Sub"} {
			if err := store.EnsureCatalogPath(tx, p, 0, 0, false); err != nil {
				return err
			}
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
		authors := map[string]int{}
		series := map[string]int{}
		for _, sb := range books {
			if sb.auth != "" {
				authors[sb.auth] = sb.lang
			}
			if sb.series != "" {
				series[sb.series] = sb.lang
			}
		}
		for name, lc := range authors {
			raw, _ := json.Marshal(store.AuthorRec{Name: name, LangCode: lc})
			if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
				return err
			}
		}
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
			if sb.uid == 7 {
				b.Path = "Lib"
				b.CatType = store.CatInpx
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
			"allcatalogs": 2, "allbooks": 6, "allauthors": 5, "allgenres": 2, "allseries": 2,
		}
		for name, v := range counters {
			if err := store.PutCounter(tx, name, v); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("meta")).Put([]byte("last_scan"), []byte("2026-01-01T00:00:00Z")); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DataDir: filepath.Join(tmp, "data"), RootLib: rootLib, TempDir: filepath.Join(tmp, "temp")}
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

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("json: %v\n%s", err, w.Body.String())
	}
}

func TestInfo(t *testing.T) {
	_, srv := seedStore(t)
	var resp infoResponse
	decode(t, doGet(t, srv, "/api/info"), &resp)
	if resp.Title != "HomeLib" || !resp.Auth || resp.Version != appVersion {
		t.Fatalf("head: %+v", resp)
	}
	if resp.MaxItems != 60 || resp.SplitItems != 300 || !resp.DoublesHide {
		t.Fatalf("settings: %+v", resp)
	}
	st := resp.Stats
	if st.Books != 6 || st.Authors != 5 || st.Genres != 2 || st.Series != 2 || st.Catalogs != 2 {
		t.Fatalf("stats: %+v", st)
	}
	if st.LastScan != "2026-01-01T00:00:00Z" {
		t.Fatalf("lastscan = %q", st.LastScan)
	}
	if resp.RandomBook == nil || resp.RandomBook.Title == "" {
		t.Fatalf("random book missing: %+v", resp.RandomBook)
	}
	if len(resp.Scripts) != 5 || len(resp.Nozip) != 2 {
		t.Fatalf("scripts/nozip: %+v", resp)
	}
}

func TestBooksMain(t *testing.T) {
	_, srv := seedStore(t)
	var resp booksResponse
	decode(t, doGet(t, srv, "/api/books"), &resp)
	if resp.Searchtype != "m" || resp.Total != 6 || len(resp.Items) != 5 {
		t.Fatalf("resp: %+v", resp)
	}
	var war *bookItem
	for i := range resp.Items {
		if resp.Items[i].Title == "Война и мир" {
			war = &resp.Items[i]
		}
	}
	if war == nil || war.Doubles != 2 {
		t.Fatalf("doubles not reported: %+v", war)
	}
	for _, it := range resp.Items {
		if it.Links.Download0 == "" {
			t.Fatalf("missing download link: %+v", it)
		}
	}
}

func TestBooksSearchKinds(t *testing.T) {
	_, srv := seedStore(t)
	var resp booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=война"), &resp)
	if resp.Total != 2 || len(resp.Items) != 1 || resp.Items[0].Doubles != 2 {
		t.Fatalf("prefix search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=a&searchterms=Толстой+Л"), &resp)
	if resp.Total != 2 || len(resp.Items) != 1 || resp.Items[0].UID != 2 {
		t.Fatalf("author search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=g&searchterms=classic"), &resp)
	if resp.Total != 2 {
		t.Fatalf("genre search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=s&searchterms=Мир+Тьмы"), &resp)
	if resp.Total != 1 {
		t.Fatalf("series search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=d&searchterms=2"), &resp)
	if resp.Total != 1 || resp.Items[0].UID != 6 {
		t.Fatalf("doubles search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=i&searchterms=4"), &resp)
	if resp.Total != 1 || resp.Items[0].Avail != 0 || resp.Items[0].Links.Download0 != "" {
		t.Fatalf("by-id search: %+v", resp)
	}
}

func TestBooksFastIndex(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		_, err := search.Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var resp booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=война"), &resp)
	if resp.Total != 2 || len(resp.Items) != 1 || resp.Items[0].Doubles != 2 {
		t.Fatalf("prefix search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=a&searchterms=Толстой+Л"), &resp)
	if resp.Total != 2 || len(resp.Items) != 1 || resp.Items[0].UID != 2 {
		t.Fatalf("author search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=g&searchterms=classic"), &resp)
	if resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("genre search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=s&searchterms=Мир+Тьмы"), &resp)
	if resp.Total != 1 {
		t.Fatalf("series search: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?searchtype=d&searchterms=2"), &resp)
	if resp.Total != 1 || resp.Items[0].UID != 6 {
		t.Fatalf("doubles search (fast path): %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?limit=2&page=2"), &resp)
	if resp.Total != 6 || resp.Pages != 3 || resp.Page != 2 || len(resp.Items) != 2 {
		t.Fatalf("pagination: %+v", resp)
	}
	var catResp catalogResponse
	decode(t, doGet(t, srv, "/api/catalog?cat=Lib"), &catResp)
	if catResp.TotalBooks != 5 || len(catResp.Books) != 5 {
		t.Fatalf("catalog lib: %+v", catResp)
	}
	decode(t, doGet(t, srv, "/api/catalog?cat=Lib/Sub"), &catResp)
	if catResp.TotalBooks != 1 || catResp.Books[0].UID != 3 {
		t.Fatalf("catalog sub: %+v", catResp)
	}
}

func TestBooksPagination(t *testing.T) {
	_, srv := seedStore(t)
	var resp booksResponse
	decode(t, doGet(t, srv, "/api/books?limit=2&page=2"), &resp)
	if resp.Total != 6 || resp.Pages != 3 || resp.Page != 2 || len(resp.Items) != 2 {
		t.Fatalf("page 2: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?limit=2&page=99"), &resp)
	if resp.Page != 3 || len(resp.Items) != 2 {
		t.Fatalf("clip page: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/books?limit=9999"), &resp)
	if resp.Limit != 300 {
		t.Fatalf("limit cap: %+v", resp)
	}
}

func TestBooksDedupeAcrossPages(t *testing.T) {
	st, srv := seedStore(t)
	var first booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=война&limit=1"), &first)
	if first.Total != 2 || first.Pages != 1 || len(first.Items) != 1 {
		t.Fatalf("page 1: %+v", first)
	}
	if first.Items[0].UID != 2 || first.Items[0].Doubles != 2 {
		t.Fatalf("page 1 item: %+v", first.Items[0])
	}
	var second booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=война&limit=1&page=2"), &second)
	// Duplicates are folded before pagination, so page 2 clamps back to page 1.
	if second.Page != 1 || len(second.Items) != 1 || second.Items[0].UID != 2 {
		t.Fatalf("page 2: %+v", second)
	}
	var single booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=марс"), &single)
	if len(single.Items) != 1 || single.Items[0].Doubles != 0 {
		t.Fatalf("unique book must not carry a doubles badge: %+v", single.Items)
	}
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: "false", UpdateTime: "2026-01-01T00:00:00Z"})
		return tx.Bucket([]byte("settings")).Put([]byte("GOSOPDS_DOUBLES_HIDE"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var shown booksResponse
	decode(t, doGet(t, srv, "/api/books?searchtype=b&searchterms=война&limit=2"), &shown)
	if len(shown.Items) != 2 || shown.Items[0].Doubles != 0 {
		t.Fatalf("doubles hide off: %+v", shown)
	}
}

func TestBooksBadType(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/api/books?searchtype=u")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("u code = %d", w.Code)
	}
	w = doGet(t, srv, "/api/books?searchtype=x")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("x code = %d", w.Code)
	}
}

func TestPeople(t *testing.T) {
	_, srv := seedStore(t)
	var ar peopleResponse
	decode(t, doGet(t, srv, "/api/authors"), &ar)
	if ar.Total != 5 {
		t.Fatalf("authors total: %+v", ar)
	}
	if ar.Items[0].Name != "Rowling J" || ar.Items[1].Name != "Брэдбери Р" {
		t.Fatalf("authors order: %+v", ar.Items)
	}
	var tolstoy *personItem
	for i := range ar.Items {
		if ar.Items[i].Name == "Толстой Л" {
			tolstoy = &ar.Items[i]
		}
	}
	if tolstoy == nil || tolstoy.BookCount != 2 || tolstoy.LangCode != 1 {
		t.Fatalf("tolstoy: %+v", tolstoy)
	}
	decode(t, doGet(t, srv, "/api/authors?searchtype=m&searchterms=толстой"), &ar)
	if ar.Total != 1 || ar.Items[0].Name != "Толстой Л" {
		t.Fatalf("authors filter: %+v", ar)
	}
	var sr peopleResponse
	decode(t, doGet(t, srv, "/api/series"), &sr)
	if sr.Total != 2 || sr.Items[0].Name != "Harry Potter" || sr.Items[1].Name != "Мир Тьмы" {
		t.Fatalf("series: %+v", sr)
	}
	decode(t, doGet(t, srv, "/api/series?searchtype=e&searchterms=Harry+Potter"), &sr)
	if sr.Total != 1 {
		t.Fatalf("series exact: %+v", sr)
	}
}

func TestGenres(t *testing.T) {
	_, srv := seedStore(t)
	var resp genresResponse
	decode(t, doGet(t, srv, "/api/genres"), &resp)
	if resp.Total != 1 || resp.Items[0].Section != "Художественная" || resp.Items[0].BookCount != 3 {
		t.Fatalf("sections: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/genres?section=Художественная"), &resp)
	if resp.Total != 2 || resp.Items[0].Subsection != "Классика" || resp.Items[0].BookCount != 2 ||
		resp.Items[1].Subsection != "Фэнтези" || resp.Items[1].Genre != "fantasy" {
		t.Fatalf("subsections: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/genres?section=Нет"), &resp)
	if resp.Total != 0 || len(resp.Items) != 0 {
		t.Fatalf("empty section: %+v", resp)
	}
}

func TestCatalog(t *testing.T) {
	_, srv := seedStore(t)
	var resp catalogResponse
	decode(t, doGet(t, srv, "/api/catalog"), &resp)
	if resp.Cat.Path != "." || len(resp.Children) != 1 || resp.Children[0].Path != "Lib" {
		t.Fatalf("root: %+v", resp)
	}
	if resp.TotalBooks != 0 || len(resp.Books) != 0 {
		t.Fatalf("root books: %+v", resp)
	}
	if len(resp.Breadcrumbs) != 1 || resp.Breadcrumbs[0].Path != "." {
		t.Fatalf("root crumbs: %+v", resp.Breadcrumbs)
	}
	decode(t, doGet(t, srv, "/api/catalog?cat=Lib"), &resp)
	if len(resp.Children) != 1 || resp.Children[0].Path != "Lib/Sub" {
		t.Fatalf("lib children: %+v", resp)
	}
	if resp.TotalBooks != 5 || len(resp.Books) != 5 {
		t.Fatalf("lib books: %+v", resp)
	}
	if len(resp.Breadcrumbs) != 2 || resp.Breadcrumbs[0].Path != "." || resp.Breadcrumbs[1].Path != "Lib" {
		t.Fatalf("lib crumbs: %+v", resp.Breadcrumbs)
	}
	decode(t, doGet(t, srv, "/api/catalog?cat=Lib/Sub"), &resp)
	if resp.TotalBooks != 1 || len(resp.Books) != 1 || resp.Books[0].UID != 3 {
		t.Fatalf("sub books: %+v", resp)
	}
	w := doGet(t, srv, "/api/catalog?cat=nope")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing cat code = %d", w.Code)
	}
}

func TestBook(t *testing.T) {
	_, srv := seedStore(t)
	var resp bookResponse
	decode(t, doGet(t, srv, "/api/book/1"), &resp)
	if resp.Book.UID != 1 || resp.Book.Title != "Мастер и Маргарита" {
		t.Fatalf("book: %+v", resp.Book)
	}
	if len(resp.Breadcrumbs) != 2 || resp.Breadcrumbs[1].Path != "Lib" {
		t.Fatalf("crumbs: %+v", resp.Breadcrumbs)
	}
	if len(resp.Book.Genres) != 1 || resp.Book.Genres[0].Subsection != "Классика" {
		t.Fatalf("genres: %+v", resp.Book.Genres)
	}
	if len(resp.Book.Series) != 1 || resp.Book.Series[0].Ser != "Мир Тьмы" || resp.Book.Series[0].No != 2 {
		t.Fatalf("series: %+v", resp.Book.Series)
	}
	if w := doGet(t, srv, "/api/book/999"); w.Code != http.StatusNotFound {
		t.Fatalf("missing book code = %d", w.Code)
	}
	if w := doGet(t, srv, "/api/book/abc"); w.Code != http.StatusNotFound {
		t.Fatalf("bad book code = %d", w.Code)
	}
}

func TestBookAnnotation(t *testing.T) {
	st, srv := seedStore(t)
	var resp bookResponse
	decode(t, doGet(t, srv, "/api/book/7"), &resp)
	if resp.Book.Annotation != "Тестовая аннотация книги." {
		t.Fatalf("annotation = %q", resp.Book.Annotation)
	}
	var stored store.Book
	_ = st.View(func(tx *bolt.Tx) error {
		var ok bool
		stored, ok = store.GetBook(tx, 7)
		if !ok {
			t.Fatal("book 7 missing")
		}
		return nil
	})
	if !stored.Annotated || stored.Annotation != "Тестовая аннотация книги." {
		t.Fatalf("not persisted: %+v", stored)
	}
}

func TestBookConverterLinks(t *testing.T) {
	st, srv := seedStore(t)
	put := func(key, value string) {
		t.Helper()
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
		err := st.Update(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var resp bookResponse
	decode(t, doGet(t, srv, "/api/book/1"), &resp)
	if resp.Book.Links.ConvertEPUB != "" || resp.Book.Links.ConvertMOBI != "" {
		t.Fatalf("convert links before configuration: %+v", resp.Book.Links)
	}
	put("GOSOPDS_FB2TOEPUB", "/usr/local/bin/fb2toepub.sh")
	put("GOSOPDS_FB2TOMOBI", "/usr/local/bin/fb2tomobi.sh")
	decode(t, doGet(t, srv, "/api/book/1"), &resp)
	if resp.Book.Links.ConvertEPUB != "/opds/v2/convert/1/epub/" {
		t.Fatalf("epub link = %q", resp.Book.Links.ConvertEPUB)
	}
	if resp.Book.Links.ConvertMOBI != "/opds/v2/convert/1/mobi/" {
		t.Fatalf("mobi link = %q", resp.Book.Links.ConvertMOBI)
	}
	var list booksResponse
	decode(t, doGet(t, srv, "/api/books?limit=10"), &list)
	var found bool
	for _, it := range list.Items {
		if it.UID == 1 && it.Links.ConvertEPUB == "/opds/v2/convert/1/epub/" {
			found = true
		}
	}
	if !found {
		t.Fatalf("convert link missing in list: %+v", list.Items)
	}
	var info infoResponse
	decode(t, doGet(t, srv, "/api/info"), &info)
	if !info.Fb2toepub || !info.Fb2tomobi {
		t.Fatalf("info flags: %+v", info)
	}
	put("GOSOPDS_FB2TOEPUB", "")
	put("GOSOPDS_FB2TOMOBI", "")
	var cleared bookResponse
	decode(t, doGet(t, srv, "/api/book/1"), &cleared)
	if cleared.Book.Links.ConvertEPUB != "" || cleared.Book.Links.ConvertMOBI != "" {
		t.Fatalf("convert links survived empty settings: %+v", cleared.Book.Links)
	}
}

func TestFacets(t *testing.T) {
	_, srv := seedStore(t)
	var resp facetsResponse
	decode(t, doGet(t, srv, "/api/facets?kind=books&lang=1"), &resp)
	if resp.Total != 3 || resp.Groups[0].Key != "А" || resp.Groups[0].Count != 1 ||
		resp.Groups[1].Key != "В" || resp.Groups[1].Count != 2 ||
		resp.Groups[2].Key != "М" || resp.Groups[2].Count != 2 {
		t.Fatalf("books facets: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/facets?kind=authors&lang=1"), &resp)
	if resp.Total != 2 || resp.Groups[0].Key != "Б" || resp.Groups[1].Key != "Т" {
		t.Fatalf("authors facets: %+v", resp)
	}
	decode(t, doGet(t, srv, "/api/facets?kind=series&lang=0"), &resp)
	if resp.Total != 2 || resp.Groups[0].Key != "H" || resp.Groups[1].Key != "М" {
		t.Fatalf("series facets: %+v", resp)
	}
	if w := doGet(t, srv, "/api/facets?kind=nope"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad kind code = %d", w.Code)
	}
}

func TestFacetsBadKindFixedMessage(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/api/facets?kind=invalid")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json: %v\n%s", err, w.Body.String())
	}
	msg, _ := resp["error"].(string)
	if msg != "unknown kind (books|authors|series)" {
		t.Fatalf("error message = %q, want fixed message", msg)
	}
}

func TestFacetsCharsCaseInsensitive(t *testing.T) {
	_, srv := seedStore(t)
	cases := []struct{ kind, lang, lower string }{
		{"books", "1", "м"},
		{"books", "1", "ма"},
		{"books", "1", "мас"},
		{"authors", "1", "б"},
		{"series", "0", "м"},
	}
	for _, tc := range cases {
		base := "/api/facets?kind=" + tc.kind + "&lang=" + tc.lang + "&chars="
		var lo, up facetsResponse
		decode(t, doGet(t, srv, base+tc.lower), &lo)
		decode(t, doGet(t, srv, base+strings.ToUpper(tc.lower)), &up)
		if len(lo.Groups) == 0 {
			t.Fatalf("kind=%s chars=%q: no groups", tc.kind, tc.lower)
		}
		if !reflect.DeepEqual(lo.Groups, up.Groups) {
			t.Fatalf("kind=%s chars=%q: lower %+v != upper %+v", tc.kind, tc.lower, lo.Groups, up.Groups)
		}
	}
}

func TestBookEmptySlicesAreArrays(t *testing.T) {
	_, srv := seedStore(t)
	body := doGet(t, srv, "/api/book/6").Body.String()
	if !strings.Contains(body, `"genres":[]`) || !strings.Contains(body, `"series":[]`) {
		t.Fatalf("book json empty m2m not arrays: %s", body)
	}
	if strings.Contains(body, "null") {
		t.Fatalf("book json contains null: %s", body)
	}
}

func TestFacetsJSONKeys(t *testing.T) {
	_, srv := seedStore(t)
	body := doGet(t, srv, "/api/facets?kind=books&lang=1").Body.String()
	if !strings.Contains(body, `"key"`) || !strings.Contains(body, `"count"`) {
		t.Fatalf("facets json keys missing: %s", body)
	}
	if strings.Contains(body, `"Key"`) || strings.Contains(body, `"Count"`) {
		t.Fatalf("facets json uses Go field names: %s", body)
	}
}

func TestSPA(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("spa root: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := doGet(t, srv, "/assets/missing.js"); w.Code != http.StatusNotFound {
		t.Fatalf("missing asset code = %d", w.Code)
	}
	req := httptest.NewRequest("POST", "/", nil)
	w = httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post code = %d", w.Code)
	}
}

func TestAPIUnknown(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/api/nope")
	if w.Code != http.StatusNotFound {
		t.Fatalf("code = %d", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Fatalf("body: %s", w.Body.String())
	}
}

const epubContainerXML = `<?xml version="1.0" encoding="utf-8"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

const epubContentOPF = `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uid">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Эпуб-книга</dc:title>
<dc:description>Описание epub-книги.</dc:description>
</metadata>
<manifest/><spine/>
</package>`

func TestBookAnnotationEPUBAndViewHTML(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	rootLib := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(filepath.Join(rootLib, "Lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mw, err := zw.Create("mimetype")
	if err != nil {
		t.Fatal(err)
	}
	mw.Write([]byte("application/epub+zip"))
	cw, err := zw.Create("META-INF/container.xml")
	if err != nil {
		t.Fatal(err)
	}
	cw.Write([]byte(epubContainerXML))
	ow, err := zw.Create("OEBPS/content.opf")
	if err != nil {
		t.Fatal(err)
	}
	ow.Write([]byte(epubContentOPF))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootLib, "Lib", "book8.epub"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		if err := store.EnsureCatalogPath(tx, "Lib", 0, 0, false); err != nil {
			return err
		}
		return store.PutBook(tx, store.Book{
			UID: 8, Title: "Аннотация", Filename: "book8.epub",
			Path: "Lib", Catalog: "Lib", Ext: "epub", Avail: 2,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DataDir: filepath.Join(tmp, "data"), RootLib: rootLib, TempDir: filepath.Join(tmp, "temp")}
	srv := NewServer(st, covers.NewCache(st, cfg), cfg)
	var resp bookResponse
	decode(t, doGet(t, srv, "/api/book/8"), &resp)
	if resp.Book.Annotation != "Описание epub-книги" {
		t.Fatalf("annotation = %q", resp.Book.Annotation)
	}
	if resp.Book.Links.ViewHTML != "/opds/view_html/8/" {
		t.Fatalf("viewhtml link = %q", resp.Book.Links.ViewHTML)
	}
	var stored store.Book
	_ = st.View(func(tx *bolt.Tx) error {
		var ok bool
		stored, ok = store.GetBook(tx, 8)
		if !ok {
			t.Fatal("book 8 missing")
		}
		return nil
	})
	if !stored.Annotated || stored.Annotation != "Описание epub-книги" {
		t.Fatalf("not persisted: %+v", stored)
	}
}

func TestPeopleTieOrder(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, base := range []string{"космос1", "космос2", "космос3", "космос4", "космос5", "космос6", "космос7"} {
			for _, name := range []string{strings.ToUpper(base), base} {
				raw, err := json.Marshal(store.AuthorRec{Name: name, LangCode: 1})
				if err != nil {
					return err
				}
				if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var ar peopleResponse
	decode(t, doGet(t, srv, "/api/authors?searchtype=m&searchterms=космос"), &ar)
	want := []string{"КОСМОС1", "космос1", "КОСМОС2", "космос2", "КОСМОС3", "космос3",
		"КОСМОС4", "космос4", "КОСМОС5", "космос5", "КОСМОС6", "космос6", "КОСМОС7", "космос7"}
	if ar.Total != len(want) {
		t.Fatalf("total = %d, want %d", ar.Total, len(want))
	}
	if len(ar.Items) != len(want) {
		t.Fatalf("items = %d, want %d", len(ar.Items), len(want))
	}
	for i := range want {
		if ar.Items[i].Name != want[i] {
			t.Errorf("item %d = %q, want %q", i, ar.Items[i].Name, want[i])
		}
	}
}

func TestLoginRejectsOversizedBody(t *testing.T) {
	_, srv := seedStore(t)
	body := `{"username":"admin","password":"` + strings.Repeat("a", 2<<20) + `"}`
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(body))
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400 (body over limit)", w.Code)
	}
}

func TestAdminPasswordChangeInvalidatesSessions(t *testing.T) {
	st, srv := seedStore(t)
	if _, err := auth.EnsureUser(st, "admin", "secret1", true); err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(st, "admin")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/api/admin/users/admin", strings.NewReader(`{"password":"newsecret"}`))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if _, ok := auth.SessionUser(st, token); ok {
		t.Fatal("old session survived password change")
	}
	if _, ok := auth.Authenticate(st, "admin", "newsecret"); !ok {
		t.Fatal("new password does not work")
	}
}

func TestBookUnavailableAvailZero(t *testing.T) {
	_, srv := seedStore(t)
	if w := doGet(t, srv, "/api/book/4"); w.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404 (avail=0)", w.Code)
	}
	if w := doGet(t, srv, "/api/book/1"); w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (avail=2)", w.Code)
	}
}

func TestSessionCookieSecureFlag(t *testing.T) {
	cases := []struct {
		name   string
		xff    string
		useTLS bool
		secure bool
	}{
		{"plain http", "", false, false},
		{"xff https behind proxy", "https", false, true},
		{"xff HTTPS case-insensitive", "HTTPS", false, true},
		{"direct tls", "", true, true},
		{"xff http", "http", false, false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-Proto", tc.xff)
		}
		if tc.useTLS {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		setSessionCookie(w, r, "token", time.Hour)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("%s: cookies = %d, want 1", tc.name, len(cookies))
		}
		if cookies[0].Secure != tc.secure {
			t.Fatalf("%s: Secure = %v, want %v", tc.name, cookies[0].Secure, tc.secure)
		}
	}
}

func TestLoadWebSettingsAppliesAllKeys(t *testing.T) {
	st, _ := seedStore(t)
	set := loadWebSettings(st)
	if set.title != "HomeLib" || set.maxItems != 60 || set.splitItems != 300 || !set.doublesHide {
		t.Fatalf("defaults: %+v", set)
	}
	if set.fb2toepubPath != "" || set.fb2tomobiPath != "" {
		t.Fatalf("defaults paths: %+v", set)
	}
	put := func(key, value string) {
		t.Helper()
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
		if err := st.Update(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
		}); err != nil {
			t.Fatal(err)
		}
	}
	put("GOSOPDS_TITLE", "Моя библиотека")
	put("GOSOPDS_SUBTITLE", "личная коллекция")
	put("GOSOPDS_MAXITEMS", "25")
	put("GOSOPDS_SPLITITEMS", "100")
	put("GOSOPDS_DOUBLES_HIDE", "0")
	put("GOSOPDS_FB2TOEPUB", "/opt/fb2toepub.sh")
	put("GOSOPDS_FB2TOMOBI", "/opt/fb2tomobi.sh")
	set = loadWebSettings(st)
	if set.title != "Моя библиотека" || set.subtitle != "личная коллекция" ||
		set.maxItems != 25 || set.splitItems != 100 || set.doublesHide ||
		set.fb2toepubPath != "/opt/fb2toepub.sh" || set.fb2tomobiPath != "/opt/fb2tomobi.sh" {
		t.Fatalf("overrides: %+v", set)
	}
	put("GOSOPDS_MAXITEMS", "-5")
	set = loadWebSettings(st)
	if set.maxItems != 60 {
		t.Fatalf("invalid maxitems falls back to default: %+v", set)
	}
}

func TestPeoplePaginationKeepsCounts(t *testing.T) {
	_, srv := seedStore(t)
	var ar peopleResponse
	decode(t, doGet(t, srv, "/api/authors?limit=2&page=3"), &ar)
	if ar.Total != 5 || ar.Pages != 3 || ar.Page != 3 || ar.Limit != 2 {
		t.Fatalf("pagination meta: %+v", ar)
	}
	if len(ar.Items) != 1 || ar.Items[0].Name != "Толстой Л" || ar.Items[0].BookCount != 2 {
		t.Fatalf("page items: %+v", ar.Items)
	}
	decode(t, doGet(t, srv, "/api/authors?limit=2&page=99"), &ar)
	if ar.Page != 3 || len(ar.Items) != 1 || ar.Items[0].Name != "Толстой Л" {
		t.Fatalf("page clamp: %+v", ar)
	}
}

func TestBookItemHidesServerPaths(t *testing.T) {
	_, srv := seedStore(t)
	assertNoPaths := func(t *testing.T, item map[string]any, where string) {
		t.Helper()
		for _, k := range []string{"path", "catalog"} {
			if _, ok := item[k]; ok {
				t.Fatalf("%s: field %q leaked: %+v", where, k, item)
			}
		}
		if _, ok := item["filename"]; !ok {
			t.Fatalf("%s: filename missing: %+v", where, item)
		}
	}
	var list map[string]any
	decode(t, doGet(t, srv, "/api/books?limit=5"), &list)
	items, _ := list["items"].([]any)
	if len(items) == 0 {
		t.Fatal("no items in /api/books")
	}
	assertNoPaths(t, items[0].(map[string]any), "/api/books")
	var book map[string]any
	decode(t, doGet(t, srv, "/api/book/1"), &book)
	b, _ := book["book"].(map[string]any)
	if b == nil {
		t.Fatal("no book in /api/book/1")
	}
	assertNoPaths(t, b, "/api/book/1")
	var cat map[string]any
	decode(t, doGet(t, srv, "/api/catalog?cat=Lib"), &cat)
	cbooks, _ := cat["books"].([]any)
	if len(cbooks) == 0 {
		t.Fatal("no books in /api/catalog?cat=Lib")
	}
	assertNoPaths(t, cbooks[0].(map[string]any), "/api/catalog")
}

func TestInfoVersionSingleSource(t *testing.T) {
	old := version.Value
	version.Value = "9.9.9-test"
	t.Cleanup(func() { version.Value = old })
	_, srv := seedStore(t)
	var info infoResponse
	decode(t, doGet(t, srv, "/api/info"), &info)
	if info.Version != "9.9.9-test" {
		t.Fatalf("info version = %q", info.Version)
	}
	if info.Subtitle != "Домашняя библиотека Version 9.9.9-test." {
		t.Fatalf("info subtitle = %q", info.Subtitle)
	}
}

func TestGenresSkipsEmptySection(t *testing.T) {
	st, srv := seedStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.GenreRec{Genre: "Прочее"})
		if err := tx.Bucket([]byte("genres")).Put([]byte("prochee"), raw); err != nil {
			return err
		}
		return tx.Bucket([]byte("genre_books")).Put([]byte("prochee\x00"+string(store.UIDKey(1))), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	var resp genresResponse
	decode(t, doGet(t, srv, "/api/genres"), &resp)
	if resp.Total != 1 || resp.Items[0].Section != "Художественная" || resp.Items[0].BookCount != 3 {
		t.Fatalf("sections with uncategorized genre: %+v", resp)
	}
}

func TestStaticFavicon(t *testing.T) {
	_, srv := seedStore(t)
	w := doGet(t, srv, "/static/images/favicon.ico")
	if w.Code != http.StatusOK {
		t.Fatalf("favicon code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/x-icon" {
		t.Fatalf("favicon content-type = %q", ct)
	}
	if body := w.Body.Bytes(); !bytes.HasPrefix(body, []byte{0, 0, 1, 0}) {
		t.Fatalf("favicon body is not ICO: %x", body[:8])
	}
}

func TestAdminLastAdminGuard(t *testing.T) {
	st, srv := seedStore(t)
	if _, err := auth.EnsureUser(st, "admin", "secret1", true); err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(st, "admin")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body, tok string) int {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: tok})
		w := httptest.NewRecorder()
		newMux(srv).ServeHTTP(w, req)
		return w.Code
	}
	if code := do(http.MethodPut, "/api/admin/users/admin", `{"is_admin":false}`, token); code != http.StatusBadRequest {
		t.Fatalf("demote last admin code = %d", code)
	}
	if code := do(http.MethodPut, "/api/admin/users/admin", `{"is_active":false}`, token); code != http.StatusBadRequest {
		t.Fatalf("deactivate last admin code = %d", code)
	}
	if code := do(http.MethodDelete, "/api/admin/users/admin", "", token); code != http.StatusBadRequest {
		t.Fatalf("delete last admin code = %d", code)
	}
	if _, err := auth.EnsureUser(st, "admin2", "secret2", true); err != nil {
		t.Fatal(err)
	}
	token2, err := auth.CreateSession(st, "admin2")
	if err != nil {
		t.Fatal(err)
	}
	if code := do(http.MethodPut, "/api/admin/users/admin", `{"is_admin":false}`, token2); code != http.StatusOK {
		t.Fatalf("demote with second admin code = %d", code)
	}
	if code := do(http.MethodPut, "/api/admin/users/admin2", `{"is_admin":false}`, token2); code != http.StatusBadRequest {
		t.Fatalf("demote sole admin2 code = %d", code)
	}
	if code := do(http.MethodDelete, "/api/admin/users/admin", "", token2); code != http.StatusOK {
		t.Fatalf("delete admin code = %d", code)
	}
	var exists bool
	_ = st.View(func(tx *bolt.Tx) error {
		_, exists = auth.GetStoredUser(tx, "admin")
		return nil
	})
	if exists {
		t.Fatal("admin still exists after delete")
	}
}

func TestAdminDeleteCleansSessionsAndShelves(t *testing.T) {
	st, srv := seedStore(t)
	if _, err := auth.EnsureUser(st, "admin", "secret1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.EnsureUser(st, "user1", "pass1", false); err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(st, "admin")
	if err != nil {
		t.Fatal(err)
	}
	userToken, err := auth.CreateSession(st, "user1")
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.AddToShelf(st, "user1", 1); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/admin/users/user1", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete code = %d, body: %s", w.Code, w.Body.String())
	}
	var userSessions int
	_ = st.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("sessions")).ForEach(func(k, v []byte) error {
			var rec struct {
				Username string `json:"username"`
			}
			if json.Unmarshal(v, &rec) == nil && rec.Username == "user1" {
				userSessions++
			}
			return nil
		})
	})
	if userSessions != 0 {
		t.Fatalf("user1 sessions left: %d", userSessions)
	}
	if entries := auth.ShelfList(st, "user1"); len(entries) != 0 {
		t.Fatalf("user1 shelves left: %+v", entries)
	}
	if _, ok := auth.SessionUser(st, userToken); ok {
		t.Fatal("user1 session still valid")
	}
}
