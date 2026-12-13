package opds

import (
	"fmt"
	"strconv"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/store"
)

func TestCatalogPaginatorCoversAllItemsOnce(t *testing.T) {
	cases := []struct {
		children, books, maxItems int
	}{
		{3, 100, 60},
		{59, 100, 60},
		{65, 100, 60},
		{0, 100, 60},
		{100, 0, 60},
		{7, 7, 3},
		{1, 1, 1},
		{60, 60, 60},
		{61, 0, 60},
		{0, 0, 30},
	}
	for _, c := range cases {
		total := c.children + c.books
		wantPages := (total + c.maxItems - 1) / c.maxItems
		if wantPages < 1 {
			wantPages = 1
		}
		childSeen := make(map[int]int)
		bookSeen := make(map[int]int)
		for page := 1; page <= wantPages+2; page++ {
			op := newCatalogPaginator(c.children, c.books, page, c.maxItems)
			if op.numPages != wantPages {
				t.Fatalf("(%d,%d,%d) page %d: numPages = %d, want %d",
					c.children, c.books, c.maxItems, page, op.numPages, wantPages)
			}
			if page > wantPages {
				if op.childFirst != op.childLast || op.bookFirst != op.bookLast {
					t.Errorf("(%d,%d,%d) page %d: window beyond last page must be empty",
						c.children, c.books, c.maxItems, page)
				}
				if op.hasNext {
					t.Errorf("(%d,%d,%d) page %d: hasNext beyond last page",
						c.children, c.books, c.maxItems, page)
				}
				continue
			}
			items := (op.childLast - op.childFirst) + (op.bookLast - op.bookFirst)
			if items > c.maxItems {
				t.Errorf("(%d,%d,%d) page %d: %d items exceeds maxItems %d",
					c.children, c.books, c.maxItems, page, items, c.maxItems)
			}
			if total > 0 && items == 0 {
				t.Errorf("(%d,%d,%d) page %d: empty page", c.children, c.books, c.maxItems, page)
			}
			if page > 1 && !op.hasPrevious {
				t.Errorf("(%d,%d,%d) page %d: hasPrevious lost", c.children, c.books, c.maxItems, page)
			}
			if page < wantPages && !op.hasNext {
				t.Errorf("(%d,%d,%d) page %d: hasNext lost", c.children, c.books, c.maxItems, page)
			}
			wantPrev := page - 1
			if wantPrev < 1 {
				wantPrev = 1
			}
			if op.previousPageNumber != wantPrev {
				t.Errorf("(%d,%d,%d) page %d: previousPageNumber = %d, want %d",
					c.children, c.books, c.maxItems, page, op.previousPageNumber, wantPrev)
			}
			wantNext := page + 1
			if wantNext > wantPages {
				wantNext = wantPages
			}
			if op.nextPageNumber != wantNext {
				t.Errorf("(%d,%d,%d) page %d: nextPageNumber = %d, want %d",
					c.children, c.books, c.maxItems, page, op.nextPageNumber, wantNext)
			}
			for i := op.childFirst; i < op.childLast; i++ {
				childSeen[i]++
			}
			for i := op.bookFirst; i < op.bookLast; i++ {
				bookSeen[i]++
			}
		}
		for i := 0; i < c.children; i++ {
			if childSeen[i] != 1 {
				t.Errorf("(%d,%d,%d) child %d seen %d times, want 1",
					c.children, c.books, c.maxItems, i, childSeen[i])
			}
		}
		for i := 0; i < c.books; i++ {
			if bookSeen[i] != 1 {
				t.Errorf("(%d,%d,%d) book %d seen %d times, want 1",
					c.children, c.books, c.maxItems, i, bookSeen[i])
			}
		}
	}
}

func TestCatalogsFeedPaginationCoversAllEntries(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/opds.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	const childCount = 4
	const bookCount = 10
	err = st.Update(func(tx *bolt.Tx) error {
		if err := store.EnsureCatalogPath(tx, ".", 0, 0, false); err != nil {
			return err
		}
		for i := 1; i <= childCount; i++ {
			name := fmt.Sprintf("Cat%d", i)
			if err := store.EnsureCatalogPath(tx, name, 0, 0, false); err != nil {
				return err
			}
		}
		for uid := uint64(1); uid <= bookCount; uid++ {
			b := store.Book{
				UID:          uid,
				Filename:     fmt.Sprintf("book%d.fb2", uid),
				Path:         fmt.Sprintf("./book%d.fb2", uid),
				Catalog:      ".",
				Ext:          "fb2",
				Title:        fmt.Sprintf("Book %d", uid),
				Docdate:      "2020-01-01",
				LangCode:     1,
				Filesize:     1500,
				CatType:      store.CatInp,
				Avail:        2,
				Registerdate: "2026-01-01T00:00:00Z",
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			key := ".\x00" + string(store.UIDKey(uid))
			if err := tx.Bucket([]byte("cat_books")).Put([]byte(key), []byte{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	setSetting(t, st, "GOSOPDS_AUTH", "false")
	setSetting(t, st, "GOSOPDS_MAXITEMS", "3")

	cfg := config.Config{DataDir: t.TempDir(), RootLib: t.TempDir(), TempDir: t.TempDir()}
	srv := NewServer(st, covers.NewCache(st, cfg), cfg)

	childSeen := make(map[string]int)
	bookSeen := make(map[string]int)
	path := "/opds/v2/catalogs/%2E/1/"
	pages := 0
	for path != "" && pages < 20 {
		f := mustFeed(t, doGet(t, srv, path))
		pages++
		if len(f.Entry) > 3 {
			t.Fatalf("page %d: %d entries exceed maxItems", pages, len(f.Entry))
		}
		for _, e := range f.Entry {
			if len(e.ID) > 2 && e.ID[0] == 'c' && e.ID[1] == ':' {
				childSeen[e.ID]++
				continue
			}
			bookSeen[e.ID]++
		}
		path = ""
		for _, l := range f.Link {
			if l.Rel == "next" {
				path = l.Href
			}
		}
	}

	wantPages := (childCount + bookCount + 2) / 3
	if pages != wantPages {
		t.Fatalf("walked %d pages, want %d", pages, wantPages)
	}
	for i := 1; i <= childCount; i++ {
		id := "c:Cat" + strconv.Itoa(i)
		if childSeen[id] != 1 {
			t.Errorf("%s seen %d times, want 1", id, childSeen[id])
		}
	}
	for uid := uint64(1); uid <= bookCount; uid++ {
		id := "b:" + strconv.FormatUint(uid, 10)
		if bookSeen[id] != 1 {
			t.Errorf("%s seen %d times, want 1", id, bookSeen[id])
		}
	}
	if len(childSeen)+len(bookSeen) != childCount+bookCount {
		t.Fatalf("collected %d distinct entries, want %d",
			len(childSeen)+len(bookSeen), childCount+bookCount)
	}
}
