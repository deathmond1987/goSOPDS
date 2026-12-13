package util

import (
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/search"
	"gosopds/internal/store"
)

func TestClearDropsSearchIndex(t *testing.T) {
	st := testStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for i, title := range []string{"Марс", "Мария"} {
			b := store.Book{UID: uint64(i + 1), Title: title, Docdate: "2026-01-01", Avail: 2}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := search.IndexBook(tx, b.UID, title, b.Docdate, b.Avail); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Put([]byte("idx_state"), []byte("done")); err != nil {
			return err
		}
		if err := meta.Put([]byte("dkey_state"), []byte("done")); err != nil {
			return err
		}
		return meta.Put([]byte("idx_progress"), []byte("00000000000000000001"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := clear(st); err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		for _, name := range []string{"tok", "chars", "ttl", "tuid", "dkey"} {
			b := tx.Bucket([]byte(name))
			if b == nil {
				t.Errorf("bucket %s dropped by clear", name)
				continue
			}
			n := 0
			b.ForEach(func(_, _ []byte) error {
				n++
				return nil
			})
			if n != 0 {
				t.Errorf("bucket %s not emptied: %d keys", name, n)
			}
		}
		meta := tx.Bucket([]byte("meta"))
		for _, key := range []string{"idx_state", "dkey_state", "idx_progress"} {
			if meta.Get([]byte(key)) != nil {
				t.Errorf("%s not reset by clear", key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
