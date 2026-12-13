package search

import (
	"fmt"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func mastertaTitles(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("МАСТЕР И МАРГАРИТА %02d", i+1)
	}
	return out
}

func tokUIDs(t *testing.T, st *store.Store, tri string) []uint64 {
	t.Helper()
	var list []uint64
	if err := st.View(func(tx *bolt.Tx) error {
		list = loadUIDs(tx, "tok", tri+"\x00")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return list
}

func addBook(t *testing.T, st *store.Store, uid uint64, title string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: uid, Title: title, Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		return IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteUIDKeepsLiveUIDsAcrossChunks(t *testing.T) {
	old := chunkUIDs
	chunkUIDs = 3
	defer func() { chunkUIDs = old }()

	st := newTestStore(t)
	titles := mastertaTitles(10)
	seedBooks(t, st, titles)

	if err := st.Update(func(tx *bolt.Tx) error {
		return UnindexBook(tx, 5, titles[4])
	}); err != nil {
		t.Fatal(err)
	}
	addBook(t, st, 11, "МАСТЕР И МАРГАРИТА 11")

	got := tokUIDs(t, st, "МАС")
	seen := map[uint64]int{}
	for _, u := range got {
		seen[u]++
	}
	if seen[0] != 0 {
		t.Errorf("tombstone zero leaked into loadUIDs: %v", got)
	}
	if seen[5] != 0 {
		t.Errorf("deleted uid 5 still indexed: %v", got)
	}
	for _, u := range []uint64{1, 2, 3, 4, 6, 7, 8, 9, 10, 11} {
		if seen[u] != 1 {
			t.Errorf("uid %d count = %d, want 1; list = %v", u, seen[u], got)
		}
	}
}

func TestSearchAfterUnindexAndReindex(t *testing.T) {
	old := chunkUIDs
	chunkUIDs = 3
	defer func() { chunkUIDs = old }()

	st := newTestStore(t)
	titles := mastertaTitles(10)
	seedBooks(t, st, titles)

	if err := st.Update(func(tx *bolt.Tx) error {
		return UnindexBook(tx, 5, titles[4])
	}); err != nil {
		t.Fatal(err)
	}
	addBook(t, st, 11, "МАСТЕР И МАРГАРИТА 11")

	err := st.View(func(tx *bolt.Tx) error {
		books, err := SearchBooks(tx, KindContains, "МАСТЕР И МАРГАРИТА")
		if err != nil {
			return err
		}
		if len(books) != 10 {
			t.Errorf("contains search returned %d books, want 10", len(books))
		}
		ids := map[uint64]bool{}
		for _, b := range books {
			ids[b.UID] = true
		}
		if ids[5] {
			t.Error("unindexed book 5 present in results")
		}
		for _, u := range []uint64{1, 2, 3, 4, 6, 7, 8, 9, 10, 11} {
			if !ids[u] {
				t.Errorf("book %d missing from results", u)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFacetCountsSkipTombstones(t *testing.T) {
	old := chunkUIDs
	chunkUIDs = 3
	defer func() { chunkUIDs = old }()

	st := newTestStore(t)
	titles := mastertaTitles(5)
	seedBooks(t, st, titles)

	if err := st.Update(func(tx *bolt.Tx) error {
		return UnindexBook(tx, 3, titles[2])
	}); err != nil {
		t.Fatal(err)
	}

	err := st.View(func(tx *bolt.Tx) error {
		groups, err := facetGroupsIndexed(tx, 1, "МА", 3)
		if err != nil {
			return err
		}
		if len(groups) != 1 {
			t.Fatalf("groups = %+v, want single group МАС", groups)
		}
		if groups[0].Key != "МАС" || groups[0].Count != 4 {
			t.Errorf("group = %+v, want {Key:МАС Count:4}", groups[0])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteUIDIdempotentAndMissing(t *testing.T) {
	old := chunkUIDs
	chunkUIDs = 3
	defer func() { chunkUIDs = old }()

	st := newTestStore(t)
	seedBooks(t, st, mastertaTitles(3))

	err := st.Update(func(tx *bolt.Tx) error {
		if err := deleteUID(tx, "tok", "МАС\x00", 999); err != nil {
			return err
		}
		if err := deleteUID(tx, "tok", "МАС\x00", 2); err != nil {
			return err
		}
		return deleteUID(tx, "tok", "МАС\x00", 2)
	})
	if err != nil {
		t.Fatal(err)
	}
	got := tokUIDs(t, st, "МАС")
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Errorf("list = %v, want [1 3]", got)
	}
}

func TestReindexStatsCountMetaOnly(t *testing.T) {
	st := newTestStore(t)
	title := "Абвгджд"
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{UID: 1, Title: title, Docdate: "2020-01-01", Avail: 2}
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	var stats ReindexStats
	err = st.Update(func(tx *bolt.Tx) error {
		var err error
		stats, err = Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTokens := len(Trigrams(SearchTitle(title)))
	if wantTokens == 0 {
		t.Fatal("test title produces no trigrams")
	}
	if stats.Tokens != wantTokens {
		t.Errorf("Tokens = %d, want %d (distinct trigram meta keys)", stats.Tokens, wantTokens)
	}
	if stats.Facets != 3 {
		t.Errorf("Facets = %d, want 3 (prefixes l=1..3)", stats.Facets)
	}
}
