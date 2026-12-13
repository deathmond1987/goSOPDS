package search

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func setBookAvail(t *testing.T, st *store.Store, uid uint64, avail int) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		bk, ok := store.GetBook(tx, uid)
		if !ok {
			return fmt.Errorf("book %d not found", uid)
		}
		bk.Avail = avail
		if err := store.PutBook(tx, bk); err != nil {
			return err
		}
		return UpdateBookIndex(tx, bk)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func retitleBook(t *testing.T, st *store.Store, uid uint64, title string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		bk, ok := store.GetBook(tx, uid)
		if !ok {
			return fmt.Errorf("book %d not found", uid)
		}
		bk.Title = title
		if err := store.PutBook(tx, bk); err != nil {
			return err
		}
		return UpdateBookIndex(tx, bk)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func hideBookOnly(t *testing.T, st *store.Store, uid uint64) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		bk, ok := store.GetBook(tx, uid)
		if !ok {
			return fmt.Errorf("book %d not found", uid)
		}
		bk.Avail = 0
		return store.PutBook(tx, bk)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func facetMap(t *testing.T, st *store.Store, lang int, chars string) map[string]int {
	t.Helper()
	out := make(map[string]int)
	for _, g := range facetGroupsOf(t, st, lang, chars) {
		out[g.Key] = g.Count
	}
	return out
}

func liveFacetMap(t *testing.T, st *store.Store, lang int, chars string) map[string]int {
	t.Helper()
	level := len([]rune(chars)) + 1
	out := make(map[string]int)
	err := st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("books")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var bk store.Book
			if err := json.Unmarshal(v, &bk); err != nil {
				return err
			}
			if bk.Avail == 0 {
				continue
			}
			stTitle := SearchTitle(bk.Title)
			if langCodeOf(stTitle) != lang || !strings.HasPrefix(stTitle, chars) {
				continue
			}
			sr := []rune(stTitle)
			end := level
			if end > len(sr) {
				end = len(sr)
			}
			out[string(sr[:end])]++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertFacetMap(t *testing.T, st *store.Store, lang int, chars string) {
	t.Helper()
	got := facetMap(t, st, lang, chars)
	want := liveFacetMap(t, st, lang, chars)
	if !equalFacetMap(got, want) {
		t.Errorf("lang=%d chars=%q: got %v want %v", lang, chars, got, want)
	}
}

func tokenUIDs(t *testing.T, st *store.Store, tri string) []uint64 {
	t.Helper()
	var out []uint64
	err := st.View(func(tx *bolt.Tx) error {
		out = loadUIDs(tx, "tok", tri+"\x00")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equalFacetMap(got, want map[string]int) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func TestFacetGroupsSkipUnavailableBooks(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{
		"МАСТЕР и Маргарита", "Мастерская", "Марс", "Мария", "Пиковая дама", "The Hobbit",
	})
	setBookAvail(t, st, 3, 0)
	setBookAvail(t, st, 6, 0)
	for _, tc := range []struct {
		lang  int
		chars string
	}{
		{1, ""}, {1, "М"}, {1, "МА"}, {1, "МАР"}, {1, "МАСТЕРС"}, {1, "П"}, {1, "ПИК"},
		{2, ""}, {2, "THE"}, {3, ""}, {9, ""},
	} {
		assertFacetMap(t, st, tc.lang, tc.chars)
	}
}

func TestUpdateBookIndexMaintainsFacetsOnAvailChange(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{"Марс", "Мария", "Мастерская"})
	want := map[string]int{"МАР": 2, "МАС": 1}
	if got := facetMap(t, st, 1, "МА"); !equalFacetMap(got, want) {
		t.Fatalf("before: got %v want %v", got, want)
	}
	setBookAvail(t, st, 1, 0)
	want = map[string]int{"МАР": 1, "МАС": 1}
	if got := facetMap(t, st, 1, "МА"); !equalFacetMap(got, want) {
		t.Errorf("avail=0: got %v want %v", got, want)
	}
	if uids := tokenUIDs(t, st, "МАР"); len(uids) != 2 {
		t.Errorf("token МАР holds %v, want the unavailable book kept for admin search", uids)
	}
	setBookAvail(t, st, 1, 2)
	want = map[string]int{"МАР": 2, "МАС": 1}
	if got := facetMap(t, st, 1, "МА"); !equalFacetMap(got, want) {
		t.Errorf("avail=2: got %v want %v", got, want)
	}
	if uids := tokenUIDs(t, st, "МАР"); len(uids) != 2 {
		t.Errorf("token МАР holds %v, want 2 uids", uids)
	}
}

func TestUpdateBookIndexMovesFacetsOnRetitle(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{"Марс", "Мария"})
	if uids := tokenUIDs(t, st, "МАР"); len(uids) != 2 {
		t.Fatalf("token МАР holds %v, want 2 uids", uids)
	}
	retitleBook(t, st, 1, "Пиковая дама")
	if uids := tokenUIDs(t, st, "МАР"); len(uids) != 1 || uids[0] != 2 {
		t.Errorf("token МАР holds %v, want [2]", uids)
	}
	if uids := tokenUIDs(t, st, "ПИК"); len(uids) != 1 || uids[0] != 1 {
		t.Errorf("token ПИК holds %v, want [1]", uids)
	}
	for _, chars := range []string{"М", "МА", "П", "ПИК", "ПИКОВАЯ"} {
		assertFacetMap(t, st, 1, chars)
	}
	if got := facetMap(t, st, 1, "МА"); !equalFacetMap(got, map[string]int{"МАР": 1}) {
		t.Errorf("retitled book still in facet М: %v", got)
	}
}

func TestFacetGroupsDeepSkipsUnavailable(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{"Марс", "Мария", "Марсель"})
	hideBookOnly(t, st, 1)
	got := facetMap(t, st, 1, "МАР")
	want := map[string]int{"МАРИ": 1, "МАРС": 1}
	if !equalFacetMap(got, want) {
		t.Errorf("deep facet: got %v want %v", got, want)
	}
	assertFacetMap(t, st, 1, "МАР")
}

func TestReindexHealsStaleFacets(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{"Марс", "Мария", "Марсель"})
	hideBookOnly(t, st, 1)
	if err := st.Update(func(tx *bolt.Tx) error {
		_, err := Reindex(tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, chars := range []string{"", "М", "МА", "МАР", "МАРИЯ"} {
		assertFacetMap(t, st, 1, chars)
	}
}
