package search

import (
	"path/filepath"
	"strconv"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func seedDupBooks(t *testing.T, st *store.Store) {
	t.Helper()
	books := []store.Book{
		{UID: 1, Title: "Война и мир", Authors: []string{"Толстой Л"}, Docdate: "2001-01-01", Avail: 2, Catalog: "Lib"},
		{UID: 2, Title: "Война и мир", Authors: []string{"Толстой Л.Н."}, Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"},
		{UID: 3, Title: "война и мир", Authors: []string{"Толстой Л"}, Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"},
		{UID: 4, Title: "Война и мир", Authors: []string{"Толстой Л"}, Docdate: "1999-01-01", Avail: 0, Catalog: "Lib"},
		{UID: 5, Title: "  Война и мир  ", Authors: []string{"Толстой Л"}, Docdate: "2010-01-01", Avail: 2, Catalog: "Lib"},
		{UID: 6, Title: "Марс", Authors: []string{"Толстой Л"}, Docdate: "2022-01-01", Avail: 2, Catalog: "Lib"},
	}
	err := st.Update(func(tx *bolt.Tx) error {
		for _, b := range books {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func dupUIDs(t *testing.T, st *store.Store, baseUID uint64) []uint64 {
	t.Helper()
	var out []uint64
	err := st.View(func(tx *bolt.Tx) error {
		base, ok := store.GetBook(tx, baseUID)
		if !ok {
			t.Fatalf("book %d missing", baseUID)
		}
		dups, err := Duplicates(tx, base)
		if err != nil {
			return err
		}
		for _, b := range dups {
			out = append(out, b.UID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equalUIDs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDuplicatesFastAndFallback(t *testing.T) {
	st := newTestStore(t)
	seedDupBooks(t, st)
	err := st.Update(func(tx *bolt.Tx) error {
		_, err := Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []uint64{3, 5}
	if got := dupUIDs(t, st, 1); !equalUIDs(got, want) {
		t.Fatalf("fast path: got %v, want %v", got, want)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("dkey")).Delete(dkeyKey("  Война и мир  ", 5))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := dupUIDs(t, st, 1); !equalUIDs(got, []uint64{3}) {
		t.Fatalf("dkey entry not used: got %v, want [3]", got)
	}
	setIdxState(t, st, "none")
	if got := dupUIDs(t, st, 1); !equalUIDs(got, want) {
		t.Fatalf("fallback: got %v, want %v", got, want)
	}
	setIdxState(t, st, "done")
	err = st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("meta")).Delete([]byte("dkey_state"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := dupUIDs(t, st, 1); !equalUIDs(got, want) {
		t.Fatalf("stale index: got %v, want %v", got, want)
	}
}

func TestUnindexRemovesDkeyEntry(t *testing.T) {
	st := newTestStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: 7, Title: "Тест", Authors: []string{"Автор А"}, Docdate: "2020-01-01", Avail: 2}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return IndexBook(tx, 7, b.Title, b.Docdate, b.Avail)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("dkey")).Get(dkeyKey("Тест", 7)) == nil {
			t.Fatal("dkey entry missing after IndexBook")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		return UnindexBook(tx, 7, "Тест")
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("dkey")).Get(dkeyKey("Тест", 7)) != nil {
			t.Fatal("dkey entry still present after UnindexBook")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func BenchmarkDuplicates(b *testing.B) {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	err = st.Update(func(tx *bolt.Tx) error {
		if err := store.PutBook(tx, store.Book{UID: 1, Title: "Один", Authors: []string{"А"}, Docdate: "2020-01-01", Avail: 2}); err != nil {
			return err
		}
		if err := store.PutBook(tx, store.Book{UID: 2, Title: "Один", Authors: []string{"А"}, Docdate: "2021-01-01", Avail: 2}); err != nil {
			return err
		}
		for i := 3; i <= 20002; i++ {
			bk := store.Book{UID: uint64(i), Title: "Книга " + strconv.Itoa(i), Authors: []string{"Автор"}, Docdate: "2020-01-01", Avail: 2}
			if err := store.PutBook(tx, bk); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		_, err := Reindex(tx)
		return err
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err = st.View(func(tx *bolt.Tx) error {
			base, ok := store.GetBook(tx, 1)
			if !ok {
				b.Fatal("base missing")
			}
			_, err := Duplicates(tx, base)
			return err
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
