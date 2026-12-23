package bot

import (
	"fmt"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/covers"
	"gosopds/internal/store"
)

func TestFacetsSkipUnavailableBooks(t *testing.T) {
	st, cfg := seedStore(t, []seedBook{
		{1, "Война и мир", "Толстой Л", "fb2", "", 0, "classic", "ru", ""},
		{2, "Анна Каренина", "Толстой Л", "fb2", "Толстой", 1, "classic", "ru", ""},
	})
	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 2)
		if !ok {
			return fmt.Errorf("book 2 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	b := New(st, covers.NewCache(st, cfg), cfg)
	err = st.View(func(tx *bolt.Tx) error {
		hits := b.authorFacets(tx, "толстой", authorFacetLimit, authorBookLimit)
		if len(hits) != 1 {
			return fmt.Errorf("author facets = %d, want 1", len(hits))
		}
		if len(hits[0].Books) != 1 || hits[0].Books[0].UID != 1 {
			got := make([]uint64, 0, len(hits[0].Books))
			for _, bk := range hits[0].Books {
				got = append(got, bk.UID)
			}
			return fmt.Errorf("author books = %v, want [1]", got)
		}
		shits := b.seriesFacets(tx, "толстой", authorFacetLimit, authorBookLimit)
		if len(shits) != 0 {
			return fmt.Errorf("series facets = %d, want 0", len(shits))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
