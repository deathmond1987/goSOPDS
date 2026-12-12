package search

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func setIdxState(t *testing.T, st *store.Store, state string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("meta")).Put([]byte("idx_state"), []byte(state))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func getIdxState(t *testing.T, st *store.Store) string {
	t.Helper()
	var v string
	err := st.View(func(tx *bolt.Tx) error {
		v = string(tx.Bucket([]byte("meta")).Get([]byte("idx_state")))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

type fastRes struct {
	uids  []uint64
	total int
	page  int
}

func collectResults(t *testing.T, st *store.Store) map[string]fastRes {
	t.Helper()
	queries := []string{
		"мастер", "МАСТЕР", "маргарита", "и мар", "преступление",
		"Ё", "the", "1984", "★", "аба", "xyz", "марс", "война", "иг", "zzz",
		"Мастер и Маргарита", "MASTER",
	}
	out := map[string]fastRes{}
	err := st.View(func(tx *bolt.Tx) error {
		for _, kind := range []Kind{KindContains, KindPrefix} {
			for _, q := range queries {
				books, err := SearchBooks(tx, kind, q)
				if err != nil {
					return err
				}
				key := fmt.Sprintf("%d/%s/all", kind, q)
				out[key] = fastRes{uids: uidsOf(books), total: len(books), page: 1}
				for _, page := range []int{1, 2, 7, 99} {
					pb, total, cp, err := SearchBooksPage(tx, kind, q, page, 5)
					if err != nil {
						return err
					}
					key := fmt.Sprintf("%d/%s/p%d", kind, q, page)
					out[key] = fastRes{uids: uidsOf(pb), total: total, page: cp}
				}
			}
		}
		for _, page := range []int{1, 2, 5, 99} {
			pb, total, cp, err := SearchBooksPage(tx, KindContains, "", page, 5)
			if err != nil {
				return err
			}
			out[fmt.Sprintf("empty/p%d", page)] = fastRes{uids: uidsOf(pb), total: total, page: cp}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFastPathParity(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, parityTitles)
	legacy := collectResults(t, st)
	setIdxState(t, st, "done")
	fast := collectResults(t, st)
	for key, want := range legacy {
		got, ok := fast[key]
		if !ok {
			t.Errorf("%s: missing in fast results", key)
			continue
		}
		if got.total != want.total || got.page != want.page ||
			strings.Join(uids(got.uids), ",") != strings.Join(uids(want.uids), ",") {
			t.Errorf("%s: fast=%+v legacy=%+v", key, got, want)
		}
	}
}

func seedRawBooks(t *testing.T, st *store.Store) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		for i, title := range parityTitles {
			b := store.Book{
				UID:     uint64(i + 1),
				Title:   title,
				Docdate: fmt.Sprintf("20%02d-0%d-01", 10+i%10, 1+i%9),
				Avail:   2,
				Catalog: "Lib",
			}
			if i == 5 {
				b.Avail = 0
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
				return err
			}
		}
		for _, name := range []string{"ttl", "tuid"} {
			if err := tx.DeleteBucket([]byte(name)); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Delete([]byte("idx_progress")); err != nil {
			return err
		}
		return meta.Delete([]byte("idx_state"))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBackfillTitles(t *testing.T) {
	st := newTestStore(t)
	seedRawBooks(t, st)
	BackfillTitles(context.Background(), st, discardLog())
	if got := getIdxState(t, st); got != "done" {
		t.Fatalf("idx_state = %q, want done", got)
	}
	err := st.View(func(tx *bolt.Tx) error {
		for _, q := range []string{"мастер", "мар", "война", "zzz", ""} {
			up := strings.ToUpper(q)
			for _, kind := range []Kind{KindContains, KindPrefix} {
				got, _, _, err := SearchBooksPage(tx, kind, q, 1, 60)
				if err != nil {
					return err
				}
				sel := []store.Book{}
				for _, b := range allBooks(t, st) {
					if b.Avail != 0 && (q == "" || matchKind(kind, SearchTitle(b.Title), up)) {
						sel = append(sel, b)
					}
				}
				if q != "" {
					sortByTitleDescDate(sel)
				}
				if strings.Join(uids(uidsOf(got)), ",") != strings.Join(uids(uidsOf(sel)), ",") {
					t.Errorf("kind=%d q=%q: got %v want %v", kind, q, uidsOf(got), uidsOf(sel))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		st.View(func(tx *bolt.Tx) error {
			c := tx.Bucket([]byte("tuid")).Cursor()
			for k, _ := c.First(); k != nil; k, _ = c.Next() {
				n++
			}
			return nil
		})
		return n
	}
	before := count()
	BackfillTitles(context.Background(), st, discardLog())
	if after := count(); after != before {
		t.Errorf("rerun changed tuid size: %d -> %d", before, after)
	}
}

func TestBackfillResume(t *testing.T) {
	st := newTestStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for i := 1; i <= 6; i++ {
			b := store.Book{UID: uint64(i), Title: fmt.Sprintf("Книга %d", i), Docdate: "2020-01-01", Avail: 2}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Put([]byte("idx_state"), []byte("building")); err != nil {
			return err
		}
		return meta.Put([]byte("idx_progress"), store.UIDKey(3))
	})
	if err != nil {
		t.Fatal(err)
	}
	BackfillTitles(context.Background(), st, discardLog())
	var got []uint64
	err = st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("tuid")).Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			got = append(got, parseUID(t, k))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(uids(got), ",") != "4,5,6" {
		t.Errorf("resume: got %v want [4 5 6]", got)
	}
}

func TestIndexMaintenance(t *testing.T) {
	st := newTestStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{
			UID: 1, Title: "Мастер и Маргарита", Docdate: "2020-01-01", Avail: 2,
			Authors: []string{"Толстой Л"}, Genres: []string{"classic"},
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
			return err
		}
		uidKey := string(store.UIDKey(1))
		if err := tx.Bucket([]byte("genre_books")).Put([]byte("classic\x00"+uidKey), []byte{}); err != nil {
			return err
		}
		return tx.Bucket([]byte("author_books")).Put([]byte("Толстой Л\x00"+uidKey), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 1)
		if !ok {
			return fmt.Errorf("book missing")
		}
		if err := UnindexBook(tx, 1, b.Title); err != nil {
			return err
		}
		b.Title = "Марс"
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return IndexBook(tx, 1, b.Title, b.Docdate, b.Avail)
	})
	if err != nil {
		t.Fatal(err)
	}
	setIdxState(t, st, "done")
	err = st.View(func(tx *bolt.Tx) error {
		old, _, _, err := SearchBooksPage(tx, KindPrefix, "мастер", 1, 60)
		if err != nil {
			return err
		}
		if len(old) != 0 {
			t.Errorf("old title still searchable: %v", uidsOf(old))
		}
		got, _, _, err := SearchBooksPage(tx, KindPrefix, "марс", 1, 60)
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].UID != 1 {
			t.Errorf("retitle prefix: got %v", uidsOf(got))
		}
		gb, total, _, err := SearchGenrePage(tx, "classic", 1, 60)
		if err != nil {
			return err
		}
		if total != 1 || len(gb) != 1 || gb[0].UID != 1 {
			t.Errorf("genre page after retitle: total=%d uids=%v", total, uidsOf(gb))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 1)
		if !ok {
			return fmt.Errorf("book missing")
		}
		b.Avail = 0
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return UpdateBookIndex(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		gb, total, _, err := SearchGenrePage(tx, "classic", 1, 60)
		if err != nil {
			return err
		}
		if total != 0 || len(gb) != 0 {
			t.Errorf("avail=0 in genre page: total=%d", total)
		}
		sb, err := SearchBooks(tx, KindContains, "марс")
		if err != nil {
			return err
		}
		if len(sb) != 1 {
			t.Errorf("avail=0 in unpaged search: %v", uidsOf(sb))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
