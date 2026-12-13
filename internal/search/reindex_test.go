package search

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func seedReindexBooks(t *testing.T, st *store.Store, n int) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		for i := 1; i <= n; i++ {
			avail := 2
			if i%7 == 0 {
				avail = 0
			}
			b := store.Book{
				UID:      uint64(i),
				Title:    fmt.Sprintf("Книга %05d", i),
				Docdate:  fmt.Sprintf("20%02d-0%d-01", 10+i%10, 1+i%9),
				LangCode: 1,
				CatType:  store.CatInp,
				Avail:    avail,
			}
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

func dumpReindexBuckets(t *testing.T, st *store.Store) map[string]map[string]string {
	t.Helper()
	out := make(map[string]map[string]string, len(reindexBuckets))
	err := st.View(func(tx *bolt.Tx) error {
		for _, name := range reindexBuckets {
			m := make(map[string]string)
			b := tx.Bucket([]byte(name))
			if b == nil {
				out[name] = m
				return nil
			}
			if err := b.ForEach(func(k, v []byte) error {
				m[string(k)] = string(v)
				return nil
			}); err != nil {
				return err
			}
			out[name] = m
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func reindexMeta(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	m := make(map[string]string)
	err := st.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("meta")).ForEach(func(k, v []byte) error {
			m[string(k)] = string(v)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReindexAllMatchesReindex(t *testing.T) {
	const n = 25
	old := reindexChunk
	reindexChunk = 3
	t.Cleanup(func() { reindexChunk = old })

	chunked := newTestStore(t)
	seedReindexBooks(t, chunked, n)
	got, err := ReindexAll(context.Background(), chunked, nil)
	if err != nil {
		t.Fatal(err)
	}

	single := newTestStore(t)
	seedReindexBooks(t, single, n)
	var want ReindexStats
	err = single.Update(func(tx *bolt.Tx) error {
		var err error
		want, err = Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if got != want {
		t.Errorf("stats: chunked %+v, single %+v", got, want)
	}
	if got.Books != 22 {
		t.Errorf("live books = %d, want 22", got.Books)
	}
	gd := dumpReindexBuckets(t, chunked)
	wd := dumpReindexBuckets(t, single)
	for _, name := range reindexBuckets {
		if !reflect.DeepEqual(gd[name], wd[name]) {
			t.Errorf("bucket %s differs: chunked %d keys, single %d keys", name, len(gd[name]), len(wd[name]))
		}
	}
	m := reindexMeta(t, chunked)
	if m["idx_state"] != "done" || m["dkey_state"] != "done" {
		t.Errorf("meta: idx_state=%q dkey_state=%q", m["idx_state"], m["dkey_state"])
	}
	if _, ok := m["idx_progress"]; ok {
		t.Error("idx_progress left behind")
	}
}

func TestReindexAllRespectsCancel(t *testing.T) {
	const n = 9
	old := reindexChunk
	reindexChunk = 3
	t.Cleanup(func() { reindexChunk = old })

	st := newTestStore(t)
	seedReindexBooks(t, st, n)
	if _, err := ReindexAll(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	beforeBuckets := dumpReindexBuckets(t, st)
	beforeMeta := reindexMeta(t, st)
	if beforeMeta["idx_state"] != "done" {
		t.Fatalf("idx_state = %q, want done", beforeMeta["idx_state"])
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReindexAll(ctx, st, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if after := dumpReindexBuckets(t, st); !reflect.DeepEqual(beforeBuckets, after) {
		t.Error("cancelled reindex modified index buckets")
	}
	if after := reindexMeta(t, st); !reflect.DeepEqual(beforeMeta, after) {
		t.Errorf("cancelled reindex modified meta: %v", after)
	}

	got, err := ReindexAll(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Books != 8 {
		t.Errorf("live books = %d, want 8", got.Books)
	}
	m := reindexMeta(t, st)
	if m["idx_state"] != "done" {
		t.Errorf("idx_state = %q, want done", m["idx_state"])
	}
	if _, ok := m["idx_progress"]; ok {
		t.Error("idx_progress left behind")
	}
}

type progressCounter struct {
	n int
}

func (h *progressCounter) Enabled(context.Context, slog.Level) bool { return true }

func (h *progressCounter) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "reindex progress" {
		h.n++
	}
	return nil
}

func (h *progressCounter) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *progressCounter) WithGroup(string) slog.Handler { return h }

func TestReindexAllChunksUseSeparateTransactions(t *testing.T) {
	const n = 12
	old := reindexChunk
	reindexChunk = 4
	t.Cleanup(func() { reindexChunk = old })

	st := newTestStore(t)
	seedReindexBooks(t, st, n)
	counter := &progressCounter{}
	stats, err := ReindexAll(context.Background(), st, slog.New(counter))
	if err != nil {
		t.Fatal(err)
	}
	if counter.n != 3 {
		t.Errorf("progress logs = %d, want 3 (n=%d, chunk=%d)", counter.n, n, reindexChunk)
	}
	if stats.Books != 11 {
		t.Errorf("live books = %d, want 11", stats.Books)
	}
	if err := st.View(func(tx *bolt.Tx) error {
		if got := store.Count(tx, "books"); got != n {
			t.Errorf("books bucket = %d, want %d", got, n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
