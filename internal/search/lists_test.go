package search

import (
	"fmt"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func seedLists(t *testing.T, st *store.Store) {
	t.Helper()
	type seed struct {
		b      store.Book
		genre  string
		author string
		series string
		serNo  int
		cat    string
	}
	seeds := []seed{
		{b: store.Book{UID: 1, Title: "Война и мир", Docdate: "2020-01-01", Avail: 2},
			genre: "classic", author: "Толстой Л", series: "Мир Тьмы", serNo: 2, cat: "Lib"},
		{b: store.Book{UID: 2, Title: "Анна Каренина", Docdate: "2021-01-01", Avail: 2},
			genre: "classic", author: "Толстой Л.Н.", series: "Мир Тьмы", serNo: 1, cat: "Lib"},
		{b: store.Book{UID: 3, Title: "Воскресение", Docdate: "2019-01-01", Avail: 2},
			author: "Толстой Л.Н.", cat: "Lib/Sub"},
		{b: store.Book{UID: 4, Title: "Марс", Docdate: "2022-01-01", Avail: 0},
			cat: "Lib"},
	}
	err := st.Update(func(tx *bolt.Tx) error {
		for _, s := range seeds {
			s.b.Catalog = s.cat
			if err := store.PutBook(tx, s.b); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(s.b.UID))
			if s.genre != "" {
				if err := tx.Bucket([]byte("genre_books")).Put([]byte(s.genre+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
			}
			if s.author != "" {
				if err := tx.Bucket([]byte("authors")).Put([]byte(s.author), []byte(`{}`)); err != nil {
					return err
				}
				if err := tx.Bucket([]byte("author_books")).Put([]byte(s.author+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
			}
			if s.series != "" {
				val := []byte(fmt.Sprint(s.serNo))
				if err := tx.Bucket([]byte("series_books")).Put([]byte(s.series+"\x00"+uidKey), val); err != nil {
					return err
				}
			}
			if err := tx.Bucket([]byte("cat_books")).Put([]byte(s.cat+"\x00"+uidKey), []byte{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runBoth(t *testing.T, st *store.Store, fn func(tx *bolt.Tx) error) {
	t.Helper()
	if err := st.View(fn); err != nil {
		t.Fatal(err)
	}
}

func TestPagedListsFast(t *testing.T) {
	st := newTestStore(t)
	seedLists(t, st)
	BackfillTitles(t.Context(), st, discardLog())

	type pageRes struct {
		uids  []uint64
		total int
		page  int
	}
	collect := func() map[string]pageRes {
		out := map[string]pageRes{}
		runBoth(t, st, func(tx *bolt.Tx) error {
			gb, total, pg, err := SearchGenrePage(tx, "classic", 1, 1)
			if err != nil {
				return err
			}
			out["genre/p1"] = pageRes{uids: uidsOf(gb), total: total, page: pg}
			gb, total, pg, err = SearchGenrePage(tx, "classic", 2, 1)
			if err != nil {
				return err
			}
			out["genre/p2"] = pageRes{uids: uidsOf(gb), total: total, page: pg}
			gb, total, pg, err = SearchGenrePage(tx, "classic", 99, 1)
			if err != nil {
				return err
			}
			out["genre/over"] = pageRes{uids: uidsOf(gb), total: total, page: pg}

			ab, total, _, err := SearchAuthorPage(tx, "Толстой Л", 1, 60)
			if err != nil {
				return err
			}
			out["author/exact"] = pageRes{uids: uidsOf(ab), total: total}
			ab, total, _, err = SearchAuthorPage(tx, "толстой л.н.", 1, 60)
			if err != nil {
				return err
			}
			out["author/fold"] = pageRes{uids: uidsOf(ab), total: total}
			ab, total, _, err = SearchAuthorPage(tx, "Толстой Л.Н.", 1, 60)
			if err != nil {
				return err
			}
			out["author/exact2"] = pageRes{uids: uidsOf(ab), total: total}

			sb, total, _, err := SearchSeriesPage(tx, "Мир Тьмы", 1, 60)
			if err != nil {
				return err
			}
			out["series"] = pageRes{uids: uidsOf(sb), total: total}

			cb, total, pg, err := CatalogBooksPage(tx, "Lib", 1, 60)
			if err != nil {
				return err
			}
			out["cat/Lib"] = pageRes{uids: uidsOf(cb), total: total, page: pg}
			cb, total, _, err = CatalogBooksPage(tx, "Lib/Sub", 1, 60)
			if err != nil {
				return err
			}
			out["cat/Sub"] = pageRes{uids: uidsOf(cb), total: total}
			cb, total, pg, err = CatalogBooksPage(tx, ".", 1, 60)
			if err != nil {
				return err
			}
			out["cat/root"] = pageRes{uids: uidsOf(cb), total: total, page: pg}
			return nil
		})
		return out
	}

	fast := collect()
	setIdxState(t, st, "none")
	legacy := collect()
	setIdxState(t, st, "done")

	if strings.Join(uids(fast["genre/p1"].uids), ",") != "2" {
		t.Errorf("genre p1: %+v", fast["genre/p1"])
	}
	if strings.Join(uids(fast["genre/p2"].uids), ",") != "1" {
		t.Errorf("genre p2: %+v", fast["genre/p2"])
	}
	if fast["genre/over"].page != 2 || fast["genre/over"].total != 2 {
		t.Errorf("genre over: %+v", fast["genre/over"])
	}
	if strings.Join(uids(fast["author/exact"].uids), ",") != "1" || fast["author/exact"].total != 1 {
		t.Errorf("author exact: %+v", fast["author/exact"])
	}
	if strings.Join(uids(fast["author/fold"].uids), ",") != "2,3" || fast["author/fold"].total != 2 {
		t.Errorf("author fold: %+v", fast["author/fold"])
	}
	if strings.Join(uids(fast["author/exact2"].uids), ",") != "2,3" || fast["author/exact2"].total != 2 {
		t.Errorf("author exact2: %+v", fast["author/exact2"])
	}
	if strings.Join(uids(fast["series"].uids), ",") != "2,1" || fast["series"].total != 2 {
		t.Errorf("series: %+v", fast["series"])
	}
	if strings.Join(uids(fast["cat/Lib"].uids), ",") != "2,1" || fast["cat/Lib"].total != 2 {
		t.Errorf("cat Lib: %+v", fast["cat/Lib"])
	}
	if strings.Join(uids(fast["cat/Sub"].uids), ",") != "3" || fast["cat/Sub"].total != 1 {
		t.Errorf("cat Sub: %+v", fast["cat/Sub"])
	}
	if fast["cat/root"].total != 0 {
		t.Errorf("cat root: %+v", fast["cat/root"])
	}
	for key, want := range legacy {
		got := fast[key]
		if got.total != want.total || got.page != want.page ||
			strings.Join(uids(got.uids), ",") != strings.Join(uids(want.uids), ",") {
			t.Errorf("%s: fast=%+v legacy=%+v", key, got, want)
		}
	}
}

func TestCatalogBooksPageTieOrder(t *testing.T) {
	st := newTestStore(t)
	titles := []string{
		"венера", "ВЕНЕРА", "марс", "СОЛНЦЕ", "луна", "солнце", "ЛУНА", "СОЛНЦЕ",
		"венера", "марс", "МАРС", "СОЛНЦЕ", "марс", "ВЕНЕРА", "МАРС", "луна",
		"земля", "ЗЕМЛЯ", "ЗЕМЛЯ", "земля", "венера", "ЛУНА",
	}
	err := st.Update(func(tx *bolt.Tx) error {
		for i, title := range titles {
			uid := uint64(i + 1)
			b := store.Book{UID: uid, Title: title, Catalog: "Lib", Avail: 2, Docdate: "2020-01-01"}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(uid))
			if err := tx.Bucket([]byte("cat_books")).Put([]byte("Lib\x00"+uidKey), []byte{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	BackfillTitles(t.Context(), st, discardLog())

	collect := func() []uint64 {
		var uids []uint64
		err := st.View(func(tx *bolt.Tx) error {
			books, _, _, err := CatalogBooksPage(tx, "Lib", 1, 60)
			if err != nil {
				return err
			}
			uids = uidsOf(books)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return uids
	}

	setIdxState(t, st, "done")
	fast := collect()
	setIdxState(t, st, "none")
	legacy := collect()

	want := "1,2,9,14,21,17,18,19,20,5,7,16,22,3,10,11,13,15,4,6,8,12"
	if got := strings.Join(uids(fast), ","); got != want {
		t.Errorf("indexed order = %s, want %s", got, want)
	}
	if got := strings.Join(uids(legacy), ","); got != want {
		t.Errorf("legacy order = %s, want %s", got, want)
	}
}
