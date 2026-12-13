package search

import (
	"fmt"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const (
	m2mAuthor = "Толстой Л.Н."
	m2mGenre  = "классика"
	m2mSeries = "Собрание сочинений"
)

type m2mLink struct {
	bucket string
	name   string
}

func seedM2M(t *testing.T, st *store.Store) {
	t.Helper()
	books := []store.Book{
		{UID: 1, Title: "Война и мир", Docdate: "2020-01-01", LangCode: 1, CatType: store.CatInp, Avail: 2},
		{UID: 2, Title: "Анна Каренина", Docdate: "2021-01-01", LangCode: 1, CatType: store.CatInp, Avail: 0},
		{UID: 3, Title: "Воскресение", Docdate: "2019-01-01", LangCode: 1, CatType: store.CatInp, Avail: 2},
	}
	serno := map[uint64]string{1: "1", 2: "2", 3: "3"}
	err := st.Update(func(tx *bolt.Tx) error {
		for _, b := range books {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(b.UID))
			links := []m2mLink{
				{"author_books", m2mAuthor},
				{"series_books", m2mSeries},
			}
			if b.UID == 2 {
				links = append(links, m2mLink{"genre_books", m2mGenre})
			}
			for _, l := range links {
				key := []byte(l.name + "\x00" + uidKey)
				if err := tx.Bucket([]byte(l.bucket)).Put(key, []byte(serno[b.UID])); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func joinUIDs(books []store.Book) string {
	out := make([]string, 0, len(books))
	for _, b := range books {
		out = append(out, fmt.Sprint(b.UID))
	}
	return strings.Join(out, ",")
}

func markIndexDone(t *testing.T, st *store.Store) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("meta")).Put([]byte("idx_state"), []byte("done"))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestM2MSearchSkipsUnavailable(t *testing.T) {
	st := newTestStore(t)
	seedM2M(t, st)
	type m2mCase struct {
		name string
		want string
		fn   func(tx *bolt.Tx) ([]store.Book, error)
	}
	cases := []m2mCase{
		{"author", "1,3", func(tx *bolt.Tx) ([]store.Book, error) { return SearchBooksByAuthor(tx, m2mAuthor) }},
		{"genre", "", func(tx *bolt.Tx) ([]store.Book, error) { return SearchBooksByGenre(tx, m2mGenre) }},
		{"series", "1,3", func(tx *bolt.Tx) ([]store.Book, error) { return SearchBooksBySeries(tx, m2mSeries) }},
	}
	err := st.View(func(tx *bolt.Tx) error {
		for _, c := range cases {
			books, err := c.fn(tx)
			if err != nil {
				return err
			}
			if got := joinUIDs(books); got != c.want {
				t.Errorf("%s: got %q want %q", c.name, got, c.want)
			}
		}
		live := []struct {
			bucket string
			name   string
			want   int
		}{
			{"author_books", m2mAuthor, 2},
			{"genre_books", m2mGenre, 0},
			{"series_books", m2mSeries, 2},
		}
		for _, l := range live {
			if n := CountLive(tx, l.bucket, l.name); n != l.want {
				t.Errorf("CountLive(%s, %q) = %d, want %d", l.bucket, l.name, n, l.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkM2MPages(t *testing.T, tx *bolt.Tx) {
	t.Helper()
	type pageCase struct {
		name    string
		live    string
		admin   string
		liveFn  func(tx *bolt.Tx) ([]store.Book, int, int, error)
		adminFn func(tx *bolt.Tx) ([]store.Book, int, int, error)
	}
	cases := []pageCase{
		{
			"author", "1,3", "2,1,3",
			func(tx *bolt.Tx) ([]store.Book, int, int, error) { return SearchAuthorPage(tx, m2mAuthor, 1, 10) },
			func(tx *bolt.Tx) ([]store.Book, int, int, error) {
				return SearchAuthorPageForAdmin(tx, m2mAuthor, 1, 10)
			},
		},
		{
			"genre", "", "2",
			func(tx *bolt.Tx) ([]store.Book, int, int, error) { return SearchGenrePage(tx, m2mGenre, 1, 10) },
			func(tx *bolt.Tx) ([]store.Book, int, int, error) { return SearchGenrePageForAdmin(tx, m2mGenre, 1, 10) },
		},
		{
			"series", "1,3", "1,2,3",
			func(tx *bolt.Tx) ([]store.Book, int, int, error) { return SearchSeriesPage(tx, m2mSeries, 1, 10) },
			func(tx *bolt.Tx) ([]store.Book, int, int, error) {
				return SearchSeriesPageForAdmin(tx, m2mSeries, 1, 10)
			},
		},
	}
	for _, c := range cases {
		books, total, _, err := c.liveFn(tx)
		if err != nil {
			t.Fatal(err)
		}
		if got := joinUIDs(books); got != c.live || total != len(books) {
			t.Errorf("%s live: total=%d got %q want %q", c.name, total, got, c.live)
		}
		books, total, _, err = c.adminFn(tx)
		if err != nil {
			t.Fatal(err)
		}
		if got := joinUIDs(books); got != c.admin || total != len(books) {
			t.Errorf("%s admin: total=%d got %q want %q", c.name, total, got, c.admin)
		}
	}
}

func TestM2MPagesAvailabilityContract(t *testing.T) {
	st := newTestStore(t)
	seedM2M(t, st)
	st.View(func(tx *bolt.Tx) error {
		checkM2MPages(t, tx)
		return nil
	})
	markIndexDone(t, st)
	st.View(func(tx *bolt.Tx) error {
		checkM2MPages(t, tx)
		return nil
	})
}

func TestM2MPagesMatchCountLive(t *testing.T) {
	st := newTestStore(t)
	seedM2M(t, st)
	markIndexDone(t, st)
	err := st.View(func(tx *bolt.Tx) error {
		counts := []struct {
			bucket string
			name   string
			live   func(tx *bolt.Tx) (int, error)
		}{
			{"author_books", m2mAuthor, func(tx *bolt.Tx) (int, error) {
				_, total, _, err := SearchAuthorPage(tx, m2mAuthor, 1, 10)
				return total, err
			}},
			{"genre_books", m2mGenre, func(tx *bolt.Tx) (int, error) {
				_, total, _, err := SearchGenrePage(tx, m2mGenre, 1, 10)
				return total, err
			}},
			{"series_books", m2mSeries, func(tx *bolt.Tx) (int, error) {
				_, total, _, err := SearchSeriesPage(tx, m2mSeries, 1, 10)
				return total, err
			}},
		}
		for _, c := range counts {
			total, err := c.live(tx)
			if err != nil {
				return err
			}
			if want := CountLive(tx, c.bucket, c.name); total != want {
				t.Errorf("%s live total = %d, CountLive = %d", c.bucket, total, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
