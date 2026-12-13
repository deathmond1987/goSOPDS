package opds

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/store"
)

func bug48Store(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "bug48.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func bug48Server(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	st := bug48Store(t)
	setSetting(t, st, "GOSOPDS_AUTH", "false")
	cfg := config.Config{DataDir: t.TempDir(), RootLib: t.TempDir(), TempDir: t.TempDir()}
	cv := covers.NewCache(st, cfg)
	return st, NewServer(st, cv, cfg)
}

func catalogChildrenScanRef(tx *bolt.Tx, parent string) []store.CatalogNode {
	var out []store.CatalogNode
	c := tx.Bucket([]byte("catalog")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var n store.CatalogNode
		if json.Unmarshal(v, &n) != nil {
			continue
		}
		if n.Parent == parent {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func putNode(tx *bolt.Tx, path, name, parent string) error {
	raw, err := json.Marshal(store.CatalogNode{Path: path, Name: name, Parent: parent})
	if err != nil {
		return err
	}
	return tx.Bucket([]byte("catalog")).Put([]byte(path), raw)
}

func TestCatalogChildrenMatchesScan(t *testing.T) {
	st := bug48Store(t)
	err := st.Update(func(tx *bolt.Tx) error {
		nodes := []struct{ path, name, parent string }{
			{".", ".", ""},
			{"Lib", "Lib", "."},
			{"Lib/Sub", "Sub", "Lib"},
			{"Lib/Sub/Deep", "Deep", "Lib/Sub"},
			{"Lib/Альфа", "Альфа", "Lib"},
			{"Абв", "Абв", "."},
			{"Абв/Бет", "Бет", "Абв"},
		}
		for _, n := range nodes {
			if err := putNode(tx, n.path, n.name, n.parent); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("catalog")).Put([]byte("Lib/Bad"), []byte("{invalid"))
	})
	if err != nil {
		t.Fatal(err)
	}

	parents := []string{"", ".", "Lib", "Lib/Sub", "Lib/Sub/Deep", "Lib/Альфа", "Абв", "Абв/Бет", "Нет", "/", "Lib/Bad"}
	err = st.View(func(tx *bolt.Tx) error {
		for _, p := range parents {
			got := catalogChildren(tx, p)
			want := catalogChildrenScanRef(tx, p)
			if len(got) != len(want) {
				t.Errorf("parent %q: got %d children %v, scan gives %d %v", p, len(got), pathsOf(got), len(want), pathsOf(want))
				continue
			}
			for i := range got {
				if got[i].Path != want[i].Path || got[i].Name != want[i].Name || got[i].Parent != want[i].Parent {
					t.Errorf("parent %q child %d: got %+v, want %+v", p, i, got[i], want[i])
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func pathsOf(nodes []store.CatalogNode) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Path
	}
	return out
}

func TestFacetGroupsIndexMatchesScan(t *testing.T) {
	st := bug48Store(t)
	err := st.Update(func(tx *bolt.Tx) error {
		authors := []struct {
			name string
			lang int
		}{
			{"Толстой Л", 1},
			{"толстой л", 1},
			{"Булгаков М", 1},
			{"Rowling J", 2},
			{"бредбери р", 0},
			{"Я" + strings.Repeat("я", 200), 1},
		}
		for _, a := range authors {
			if err := store.PutAuthor(tx, a.name, store.AuthorRec{Name: a.name, LangCode: a.lang}); err != nil {
				return err
			}
		}
		series := []struct {
			name string
			lang int
		}{
			{"Мир Тьмы", 1},
			{"мир тьмы", 1},
			{"Harry Potter", 2},
		}
		for _, s := range series {
			if err := store.PutSeries(tx, s.name, store.SeriesRec{Ser: s.name, LangCode: s.lang}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	charsList := []string{"", "т", "Т", "р", "м", "х", "H", "я", "Б", strings.Repeat("х", 200)}
	langCodes := []int{0, 1, 2}
	err = st.View(func(tx *bolt.Tx) error {
		for _, lc := range langCodes {
			for _, chars := range charsList {
				l := len([]rune(chars)) + 1
				gotA := AuthorFacetGroups(tx, lc, chars)
				wantA := facetGroupKeysScan(tx, "authors", lc, chars, map[string]int{}, l)
				if fmt.Sprint(gotA) != fmt.Sprint(wantA) {
					t.Errorf("authors lc=%d chars=%q: index = %v, scan = %v", lc, chars, gotA, wantA)
				}
				gotS := SeriesFacetGroups(tx, lc, chars)
				wantS := facetGroupKeysScan(tx, "series", lc, chars, map[string]int{}, l)
				if fmt.Sprint(gotS) != fmt.Sprint(wantS) {
					t.Errorf("series lc=%d chars=%q: index = %v, scan = %v", lc, chars, gotS, wantS)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFacetGroupsFallBackWhenIndexStale(t *testing.T) {
	st := bug48Store(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"Толстой Л", "Булгаков М"} {
			if err := store.PutAuthor(tx, name, store.AuthorRec{Name: name, LangCode: 1}); err != nil {
				return err
			}
		}
		if err := store.PutSeries(tx, "Мир Тьмы", store.SeriesRec{Ser: "Мир Тьмы", LangCode: 1}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket([]byte("authors_upper")).Delete([]byte(store.NameUpper("Толстой Л") + "\x00Толстой Л")); err != nil {
			return err
		}
		return tx.DeleteBucket([]byte("series_upper"))
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		l := 2
		got := AuthorFacetGroups(tx, 0, "т")
		want := facetGroupKeysScan(tx, "authors", 0, "т", map[string]int{}, l)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("stale index: got %v, scan %v", got, want)
		}
		gotS := SeriesFacetGroups(tx, 0, "м")
		wantS := facetGroupKeysScan(tx, "series", 0, "м", map[string]int{}, l)
		if fmt.Sprint(gotS) != fmt.Sprint(wantS) {
			t.Errorf("missing index bucket: got %v, scan %v", gotS, wantS)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenresSectionsSkipEmptySection(t *testing.T) {
	st, srv := bug48Server(t)
	err := st.Update(func(tx *bolt.Tx) error {
		genres := map[string]store.GenreRec{
			"classic": {Genre: "classic", Section: "Художественная", Subsection: "Классика"},
			"orphan":  {Genre: "orphan"},
		}
		for slug, rec := range genres {
			raw, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			if err := tx.Bucket([]byte("genres")).Put([]byte(slug), raw); err != nil {
				return err
			}
		}
		books := []struct {
			uid     uint64
			title   string
			genre   string
			catalog string
		}{
			{1, "Книга раз", "classic", "Lib"},
			{2, "Книга два", "orphan", "Lib"},
		}
		for _, b := range books {
			if err := store.PutBook(tx, store.Book{
				UID: b.uid, Filename: fmt.Sprintf("book%d.fb2", b.uid),
				Path: b.catalog + fmt.Sprintf("/book%d.fb2", b.uid), Catalog: b.catalog,
				Ext: "fb2", Title: b.title, Docdate: "2020-01-01", Filesize: 100,
				CatType: store.CatInp, Avail: 2, Registerdate: "2026-01-01T00:00:00Z",
				Genres: []string{b.genre},
			}); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(b.uid))
			if err := tx.Bucket([]byte("genre_books")).Put([]byte(b.genre+"\x00"+uidKey), []byte{}); err != nil {
				return err
			}
			if err := tx.Bucket([]byte("cat_books")).Put([]byte(b.catalog+"\x00"+uidKey), []byte{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	f := mustFeed(t, doGet(t, srv, "/opds/v2/genres/"))
	if len(f.Entry) != 1 {
		t.Fatalf("sections = %d, want 1: %+v", len(f.Entry), f.Entry)
	}
	for _, e := range f.Entry {
		if e.Title == "" {
			t.Errorf("empty section title rendered: %+v", e)
		}
		for _, l := range e.Link {
			if strings.Contains(l.Href, "//") {
				t.Errorf("empty section link %q", l.Href)
			}
		}
	}
	if f.Entry[0].Title != "Художественная" {
		t.Errorf("section = %q", f.Entry[0].Title)
	}
	if !strings.Contains(f.Entry[0].Content, "Found: 1 books") {
		t.Errorf("section content = %q, orphan genre books must not be counted", f.Entry[0].Content)
	}

	f = mustFeed(t, doGet(t, srv, "/opds/v2/genres/%D0%A5%D1%83%D0%B4%D0%BE%D0%B6%D0%B5%D1%81%D1%82%D0%B2%D0%B5%D0%BD%D0%BD%D0%B0%D1%8F/"))
	if len(f.Entry) != 1 || f.Entry[0].Title != "Классика" {
		t.Fatalf("subsections = %+v", f.Entry)
	}
}
