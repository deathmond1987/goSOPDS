package search

import (
	"context"
	"fmt"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const verifyTri = "МАС"

// V1 — после UnindexBook раскладка чанков перестаёт соответствовать счётчику,
// и следующий appendUID перезаписывает чужой живой uid.
func TestVerifyIndexCorruptionAfterUnindex(t *testing.T) {
	st := newTestStore(t)
	const n = 10000
	title := func(i int) string { return fmt.Sprintf("МАСТЕР И МАРГАРИТА %05d", i) }

	err := st.Update(func(tx *bolt.Tx) error {
		for i := 1; i <= n; i++ {
			b := store.Book{UID: uint64(i), Title: title(i), Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	snapshot := func() (int, []uint64) {
		var list []uint64
		if err := st.View(func(tx *bolt.Tx) error {
			list = loadUIDs(tx, "tok", verifyTri+"\x00")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return len(list), list
	}

	beforeLen, before := snapshot()
	seenBefore := map[uint64]bool{}
	for _, u := range before {
		seenBefore[u] = true
	}
	t.Logf("токен %q: до = %d uid", verifyTri, beforeLen)

	if err := st.Update(func(tx *bolt.Tx) error {
		return UnindexBook(tx, 1, title(1))
	}); err != nil {
		t.Fatal(err)
	}

	indexErr := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: uint64(n + 1), Title: title(n + 1), Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail)
	})
	t.Logf("IndexBook после UnindexBook: err=%v", indexErr)

	afterLen, after := snapshot()
	seenAfter := map[uint64]bool{}
	for _, u := range after {
		seenAfter[u] = true
	}
	var lost []uint64
	for u := range seenBefore {
		if u == 1 {
			continue
		}
		if !seenAfter[u] {
			lost = append(lost, u)
		}
	}
	t.Logf("токен %q: после = %d uid, пропало живых uid: %d %v", verifyTri, afterLen, len(lost), head(lost, 8))

	var found int
	if err := st.View(func(tx *bolt.Tx) error {
		books, err := SearchBooks(tx, KindContains, "МАСТЕР И МАРГАРИТА")
		if err != nil {
			return err
		}
		found = len(books)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("SearchBooks(contains) = %d, ожидалось %d", found, n)

	if len(lost) > 0 {
		t.Errorf("BUG: %d живых uid молча потеряны из токенов после UnindexBook+IndexBook", len(lost))
	}
	if found != n {
		t.Errorf("BUG: contains-поиск вернул %d вместо %d", found, n)
	}
}

// V2 — BackfillTitles выставляет idx_state=done, но трigram-индекс (tok) не строит,
// поэтому contains-поиск начинает возвращать пусто.
func TestVerifyBackfillWithoutTokens(t *testing.T) {
	st := newTestStore(t)
	titles := []string{"Война и мир", "Мастер и Маргарита", "Марс", "Преступление и наказание"}
	err := st.Update(func(tx *bolt.Tx) error {
		for i, ti := range titles {
			b := store.Book{UID: uint64(i + 1), Title: ti, Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		for _, name := range []string{"tok", "chars", "ttl", "tuid"} {
			if err := tx.DeleteBucket([]byte(name)); err != nil {
				return err
			}
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("meta")).Delete([]byte("idx_state"))
	})
	if err != nil {
		t.Fatal(err)
	}

	BackfillTitles(context.Background(), st, discardLog())
	t.Logf("idx_state после BackfillTitles = %q", getIdxState(t, st))

	var contains, prefix int
	if err := st.View(func(tx *bolt.Tx) error {
		b1, err := SearchBooks(tx, KindContains, "война")
		if err != nil {
			return err
		}
		b2, err := SearchBooks(tx, KindPrefix, "война")
		if err != nil {
			return err
		}
		contains, prefix = len(b1), len(b2)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("после бэкфилла: contains('война')=%d prefix('война')=%d (ожидалось 1 и 1)", contains, prefix)
	if contains == 0 {
		t.Errorf("BUG: contains-поиск пуст после BackfillTitles, хотя книга 'Война и мир' в каталоге")
	}
}

func head(xs []uint64, n int) []uint64 {
	if len(xs) < n {
		return xs
	}
	return xs[:n]
}
