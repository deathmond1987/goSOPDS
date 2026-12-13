package opds

import (
	"strconv"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

type searchSeedBook struct {
	uid     uint64
	title   string
	auth    string
	docdate string
	avail   int
}

func seedSearchStore(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/search.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	books := []searchSeedBook{
		{1, "Книга альфа", "Толстой Л", "2020-01-01", 2},
		{2, "книга альфа", "толстой л", "2020-01-01", 2},
		{3, "Книга альфа", "Толстой Л", "2020-01-01", 2},
		{4, "Книга бета", "Булгаков М", "2020-01-01", 2},
		{5, "Книга бета", "Булгаков М", "2020-01-01", 2},
		{6, "Книга гамма", "Брэдбери Р", "2020-01-01", 0},
		{7, "Книга дельта", "Брэдбери Р", "2020-01-01", 2},
	}
	err = st.Update(func(tx *bolt.Tx) error {
		for _, sb := range books {
			b := store.Book{
				UID:          sb.uid,
				Filename:     "book" + strconv.FormatUint(sb.uid, 10) + ".fb2",
				Path:         "Lib/book" + strconv.FormatUint(sb.uid, 10) + ".fb2",
				Catalog:      "Lib",
				Ext:          "fb2",
				Title:        sb.title,
				Authors:      []string{sb.auth},
				Docdate:      sb.docdate,
				LangCode:     1,
				Filesize:     1500,
				CatType:      store.CatInp,
				Avail:        sb.avail,
				Registerdate: "2026-01-01T00:00:00Z",
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if sb.avail != 0 {
				if err := search.IndexBook(tx, sb.uid, sb.title, sb.docdate, sb.avail); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	setSetting(t, st, "GOSOPDS_AUTH", "false")
	setSetting(t, st, "GOSOPDS_MAXITEMS", "2")

	cfg := config.Config{DataDir: t.TempDir(), RootLib: t.TempDir(), TempDir: t.TempDir()}
	return st, NewServer(st, covers.NewCache(st, cfg), cfg)
}

func walkSearchFeed(t *testing.T, srv *Server, limit int) ([]string, []int) {
	t.Helper()
	var seen []string
	var sizes []int
	path := "/opds/v2/search/books/m/кни/1/"
	pages := 0
	for path != "" && pages <= limit {
		f := mustFeed(t, doGet(t, srv, path))
		pages++
		if len(f.Entry) == 0 {
			t.Fatalf("page %d (%s) is empty", pages, path)
		}
		if len(f.Entry) > 2 {
			t.Fatalf("page %d (%s): %d entries exceed maxItems", pages, path, len(f.Entry))
		}
		sizes = append(sizes, len(f.Entry))
		for _, e := range f.Entry {
			seen = append(seen, e.ID)
		}
		path = ""
		for _, l := range f.Link {
			if l.Rel == "next" {
				path = l.Href
			}
		}
	}
	if pages > limit {
		t.Fatalf("walked more than %d pages, pagination does not terminate", limit)
	}
	return seen, sizes
}

func TestSearchBooksFeedPaginatesFoldedEditions(t *testing.T) {
	_, srv := seedSearchStore(t)

	seen, sizes := walkSearchFeed(t, srv, 6)
	want := []string{"b:1", "b:4", "b:7"}
	if len(seen) != len(want) {
		t.Fatalf("entries = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("entries = %v, want %v", seen, want)
		}
	}
	wantSizes := []int{2, 1}
	if len(sizes) != len(wantSizes) {
		t.Fatalf("page sizes = %v, want %v", sizes, wantSizes)
	}
	for i := range wantSizes {
		if sizes[i] != wantSizes[i] {
			t.Fatalf("page sizes = %v, want %v", sizes, wantSizes)
		}
	}
}

func TestSearchBooksFeedShowsDoublesWhenHidden(t *testing.T) {
	st, srv := seedSearchStore(t)
	setSetting(t, st, "GOSOPDS_DOUBLES_HIDE", "false")

	seen, sizes := walkSearchFeed(t, srv, 8)
	want := []string{"b:1", "b:2", "b:3", "b:4", "b:5", "b:7"}
	if len(seen) != len(want) {
		t.Fatalf("entries = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("entries = %v, want %v", seen, want)
		}
	}
	wantSizes := []int{2, 2, 2}
	if len(sizes) != len(wantSizes) {
		t.Fatalf("page sizes = %v, want %v", sizes, wantSizes)
	}
	for i := range wantSizes {
		if sizes[i] != wantSizes[i] {
			t.Fatalf("page sizes = %v, want %v", sizes, wantSizes)
		}
	}
}
