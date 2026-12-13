package scan

import (
	"context"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func TestScanInpHealsStaleUIDMap(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	oneLine := line("Pushkin,A", "Fantasy", "Skazka", "", "0", "skazka", "1024", "", "0", "fb2", "2020-01-01", "ru") + "\n"
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": oneLine})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, ok := findBook(t, st, "skazka.fb2")
	if !ok {
		t.Fatal("skazka.fb2 not indexed after first scan")
	}
	oldUID := b.UID
	if err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("books")).Delete(store.UIDKey(oldUID))
	}); err != nil {
		t.Fatal(err)
	}
	twoLines := oneLine + line("Tolstoy,L", "classic", "Anna Karenina", "", "0", "annak", "2048", "", "0", "fb2", "2021-01-01", "ru") + "\n"
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": twoLines})
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.StaleHealed.Load() != 1 {
		t.Fatalf("StaleHealed = %d, want 1", stats.StaleHealed.Load())
	}
	if stats.BooksAdded.Load() != 2 {
		t.Fatalf("BooksAdded = %d, want 2", stats.BooksAdded.Load())
	}
	b2, ok := findBook(t, st, "skazka.fb2")
	if !ok {
		t.Fatal("skazka.fb2 not reindexed after heal")
	}
	if b2.UID == oldUID {
		t.Fatal("expected a fresh uid after heal")
	}
}

func TestMarkCatalogBooksHealsOrphans(t *testing.T) {
	s, st, _ := newTestScanner(t)
	err := st.Update(func(tx *bolt.Tx) error {
		if err := store.PutBook(tx, store.Book{UID: 2, Filename: "b.fb2", Avail: 2}); err != nil {
			return err
		}
		cb := tx.Bucket([]byte("cat_books"))
		if err := cb.Put([]byte("Books\x00"+string(store.UIDKey(1))), []byte{}); err != nil {
			return err
		}
		return cb.Put([]byte("Books\x00"+string(store.UIDKey(2))), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats := &Stats{}
	err = st.Update(func(tx *bolt.Tx) error {
		return s.markCatalogBooks(tx, "Books", 7, stats)
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.StaleHealed.Load() != 1 {
		t.Fatalf("StaleHealed = %d, want 1", stats.StaleHealed.Load())
	}
	err = st.View(func(tx *bolt.Tx) error {
		cb := tx.Bucket([]byte("cat_books"))
		if cb.Get([]byte("Books\x00"+string(store.UIDKey(1)))) != nil {
			t.Fatal("orphan cat_books entry not removed")
		}
		if cb.Get([]byte("Books\x00"+string(store.UIDKey(2)))) == nil {
			t.Fatal("live cat_books entry removed")
		}
		b2, ok := store.GetBook(tx, 2)
		if !ok || b2.Seen != 7 {
			t.Fatalf("book2 = %+v ok=%v, want Seen=7", b2, ok)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestApplyBatchHealsStaleUIDOnMarkBook(t *testing.T) {
	s, st, _ := newTestScanner(t)
	err := st.Update(func(tx *bolt.Tx) error {
		return s.st.PutUID(tx, "Books/gone.fb2", 999)
	})
	if err != nil {
		t.Fatal(err)
	}
	stats := &Stats{}
	err = st.Update(func(tx *bolt.Tx) error {
		return s.applyBatch(tx, batch{Kind: kindMarkBook, Marks: []string{"Books/gone.fb2"}}, 5, stats)
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.StaleHealed.Load() != 1 {
		t.Fatalf("StaleHealed = %d, want 1", stats.StaleHealed.Load())
	}
	var mapped bool
	err = st.View(func(tx *bolt.Tx) error {
		_, mapped = s.st.LookupUID(tx, "Books/gone.fb2")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if mapped {
		t.Fatal("stale uidmap entry not removed")
	}
}

func TestApplyFallbackBookHealsStaleUID(t *testing.T) {
	s, st, _ := newTestScanner(t)
	err := st.Update(func(tx *bolt.Tx) error {
		return s.st.PutUID(tx, "Books/file.fb2", 999)
	})
	if err != nil {
		t.Fatal(err)
	}
	stats := &Stats{}
	err = st.Update(func(tx *bolt.Tx) error {
		return s.applyFallbackBook(tx, "Books", store.CatNormal, fallbackBook{
			Filename: "file.fb2",
			Title:    "Test",
			Ext:      "fb2",
			Lang:     "en",
			Size:     1024,
		}, 9, stats)
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.StaleHealed.Load() != 1 {
		t.Fatalf("StaleHealed = %d, want 1", stats.StaleHealed.Load())
	}
	b, ok := findBook(t, st, "file.fb2")
	if !ok {
		t.Fatal("book not reindexed after heal")
	}
	if b.UID == 999 {
		t.Fatal("expected a fresh uid after heal")
	}
	var mappedUID uint64
	var mapped bool
	err = st.View(func(tx *bolt.Tx) error {
		mappedUID, mapped = s.st.LookupUID(tx, "Books/file.fb2")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !mapped || mappedUID != b.UID {
		t.Fatalf("uidmap = %d,%v; want %d,true", mappedUID, mapped, b.UID)
	}
}
