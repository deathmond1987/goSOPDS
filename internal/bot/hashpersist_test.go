package bot

import (
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func newHashStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tg.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestQueryHashPersistsAcrossRestart(t *testing.T) {
	st := newHashStore(t)
	f1 := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f1.putQueryHash(shortHash("warhammer"), "warhammer")

	f2 := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	if got := f2.queryByHash(shortHash("warhammer")); got != "warhammer" {
		t.Fatalf("query lost after restart: got %q", got)
	}
}

func TestSeriesHashPersistsAcrossRestart(t *testing.T) {
	st := newHashStore(t)
	name := "Нации Мирных"
	f1 := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f1.putSeriesHash(shortHash(name), name)

	f2 := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	if got := f2.seriesNameByHash(shortHash(name)); got != name {
		t.Fatalf("series lost after restart: got %q", got)
	}
}

func TestQueryHashExpiresByTTL(t *testing.T) {
	st := newHashStore(t)
	base := time.Now()
	f := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f.now = func() time.Time { return base }
	f.ttl = time.Hour
	f.putQueryHash(shortHash("warhammer"), "warhammer")

	f2 := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f2.now = func() time.Time { return base.Add(2 * time.Hour) }
	f2.ttl = time.Hour
	if got := f2.queryByHash(shortHash("warhammer")); got != "" {
		t.Fatalf("expired query must not be returned, got %q", got)
	}
}

func TestExpiredHashEntriesSwept(t *testing.T) {
	st := newHashStore(t)
	base := time.Now()
	f := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f.now = func() time.Time { return base }
	f.ttl = time.Hour
	f.putQueryHash(shortHash("old"), "old")

	f.now = func() time.Time { return base.Add(2 * time.Hour) }
	f.sweepEvery = time.Hour
	f.putQueryHash(shortHash("fresh"), "fresh")

	alive := 0
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tgstate"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, _ []byte) error {
			if string(k) == "q:"+shortHash("old") {
				alive++
			}
			return nil
		})
	})
	if alive != 0 {
		t.Fatal("expired entry was not swept from tgstate")
	}
}

func TestNilStoreKeepsFormatterInMemory(t *testing.T) {
	f := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, nil)
	f.putQueryHash(shortHash("warhammer"), "warhammer")
	if got := f.queryByHash(shortHash("warhammer")); got != "warhammer" {
		t.Fatalf("in-memory lookup failed: got %q", got)
	}
}

func TestQueryHashSurvivesL1Clear(t *testing.T) {
	st := newHashStore(t)
	f := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, st)
	f.putQueryHash(shortHash("warhammer"), "warhammer")
	f.clearCache()
	if got := f.queryByHash(shortHash("warhammer")); got != "warhammer" {
		t.Fatalf("query lost after L1 clear: got %q", got)
	}
}
