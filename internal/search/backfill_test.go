package search

import (
	"context"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func seedBooksOnly(t *testing.T, st *store.Store, titles []string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		for i, title := range titles {
			b := store.Book{UID: uint64(i + 1), Title: title, Docdate: "2020-01-01", Avail: 2, Catalog: "Lib"}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("meta")).Delete([]byte("idx_state"))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBackfillBuildsFullIndex(t *testing.T) {
	st := newTestStore(t)
	seedBooksOnly(t, st, []string{"Война и мир", "Мастер и Маргарита", "Марс", "Преступление и наказание"})

	BackfillTitles(context.Background(), st, discardLog())

	if got := getIdxState(t, st); got != "done" {
		t.Fatalf("idx_state = %q, want done", got)
	}

	err := st.View(func(tx *bolt.Tx) error {
		contains, err := SearchBooks(tx, KindContains, "война")
		if err != nil {
			return err
		}
		if len(contains) != 1 {
			t.Errorf("contains('война') = %d books, want 1", len(contains))
		}
		prefix, err := SearchBooks(tx, KindPrefix, "война")
		if err != nil {
			return err
		}
		if len(prefix) != 1 {
			t.Errorf("prefix('война') = %d books, want 1", len(prefix))
		}
		uids := loadUIDs(tx, "tok", "ВОЙ\x00")
		if len(uids) != 1 || uids[0] != 1 {
			t.Errorf("tok 'ВОЙ' = %v, want [1]", uids)
		}
		groups, err := facetGroupsIndexed(tx, 1, "МА", 3)
		if err != nil {
			return err
		}
		want := map[string]int{"МАР": 1, "МАС": 1}
		if len(groups) != len(want) {
			t.Fatalf("facet groups = %+v, want %v", groups, want)
		}
		for _, g := range groups {
			if want[g.Key] != g.Count {
				t.Errorf("facet group %s = %d, want %d", g.Key, g.Count, want[g.Key])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBackfillSecondRunNoDuplicates(t *testing.T) {
	st := newTestStore(t)
	seedBooksOnly(t, st, mastertaTitles(6))

	BackfillTitles(context.Background(), st, discardLog())

	snapshot := func() []uint64 {
		var list []uint64
		if err := st.View(func(tx *bolt.Tx) error {
			list = loadUIDs(tx, "tok", "МАС\x00")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return list
	}
	first := snapshot()
	if len(first) != 6 {
		t.Fatalf("after first backfill: %v, want 6 uids", first)
	}

	BackfillTitles(context.Background(), st, discardLog())

	second := snapshot()
	if len(first) != len(second) {
		t.Fatalf("second backfill changed list: %v -> %v", first, second)
	}
	seen := map[uint64]bool{}
	for _, u := range second {
		if seen[u] {
			t.Fatalf("duplicate uid %d in %v", u, second)
		}
		seen[u] = true
	}
}
