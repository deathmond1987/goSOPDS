package store

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func nameIndexPath(name string) []byte {
	return []byte(NameUpper(name) + "\x00" + name)
}

func openIndexStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "nameindex.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestNameUpperTruncates(t *testing.T) {
	if got := NameUpper("абв"); got != "АБВ" {
		t.Errorf("NameUpper = %q", got)
	}
	long := strings.Repeat("я", 200)
	got := NameUpper(long)
	if len([]rune(got)) != 128 {
		t.Errorf("len(NameUpper(long)) = %d runes, want 128", len([]rune(got)))
	}
	if NameUpper("") != "" {
		t.Errorf("NameUpper(empty) = %q", NameUpper(""))
	}
}

func TestPutAuthorAndSeriesMaintainIndex(t *testing.T) {
	st := openIndexStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		if err := PutAuthor(tx, "Толстой Л", AuthorRec{Name: "Толстой Л", LangCode: 1}); err != nil {
			return err
		}
		if err := PutAuthor(tx, "Булгаков М", AuthorRec{Name: "Булгаков М", LangCode: 1}); err != nil {
			return err
		}
		if err := PutSeries(tx, "Мир Тьмы", SeriesRec{Ser: "Мир Тьмы", LangCode: 1}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		ab := tx.Bucket([]byte("authors"))
		sb := tx.Bucket([]byte("series"))
		for _, name := range []string{"Толстой Л", "Булгаков М"} {
			if ab.Get([]byte(name)) == nil {
				t.Errorf("author %q missing", name)
			}
			if tx.Bucket([]byte("authors_upper")).Get(nameIndexPath(name)) == nil {
				t.Errorf("author index entry %q missing", name)
			}
		}
		if sb.Get([]byte("Мир Тьмы")) == nil {
			t.Error("series missing")
		}
		if tx.Bucket([]byte("series_upper")).Get(nameIndexPath("Мир Тьмы")) == nil {
			t.Error("series index entry missing")
		}
		if Count(tx, "authors") != Count(tx, "authors_upper") {
			t.Errorf("authors = %d, index = %d", Count(tx, "authors"), Count(tx, "authors_upper"))
		}
		if Count(tx, "series") != Count(tx, "series_upper") {
			t.Errorf("series = %d, index = %d", Count(tx, "series"), Count(tx, "series_upper"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPutAuthorKeepsExistingRecord(t *testing.T) {
	st := openIndexStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		if err := PutAuthor(tx, "Толстой Л", AuthorRec{Name: "Толстой Л", LangCode: 1}); err != nil {
			return err
		}
		return PutAuthor(tx, "Толстой Л", AuthorRec{Name: "Толстой Л", LangCode: 2})
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket([]byte("authors")).Get([]byte("Толстой Л"))
		if raw == nil {
			t.Fatal("author missing")
		}
		var rec AuthorRec
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
		if rec.LangCode != 1 {
			t.Errorf("LangCode = %d, want 1 (record must not be overwritten)", rec.LangCode)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNameIndexRebuiltOnOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nameindex.bolt")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		for name, lc := range map[string]int{"Толстой Л": 1, "Булгаков М": 1} {
			raw, err := json.Marshal(AuthorRec{Name: name, LangCode: lc})
			if err != nil {
				return err
			}
			if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(SeriesRec{Ser: "Мир Тьмы", LangCode: 1})
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("series")).Put([]byte("Мир Тьмы"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	err = st2.View(func(tx *bolt.Tx) error {
		if Count(tx, "authors") != Count(tx, "authors_upper") {
			t.Errorf("authors = %d, index = %d, want rebuild on open", Count(tx, "authors"), Count(tx, "authors_upper"))
		}
		if Count(tx, "series") != Count(tx, "series_upper") {
			t.Errorf("series = %d, index = %d, want rebuild on open", Count(tx, "series"), Count(tx, "series_upper"))
		}
		if tx.Bucket([]byte("authors_upper")).Get(nameIndexPath("Толстой Л")) == nil {
			t.Error("index entry for manually seeded author missing after reopen")
		}
		ver := tx.Bucket([]byte("meta")).Get([]byte("name_index"))
		if string(ver) != strconv.Itoa(NameIndexVersion) {
			t.Errorf("name_index = %q, want %d", ver, NameIndexVersion)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNameIndexRebuiltOnDrift(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nameindex.bolt")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		if err := PutAuthor(tx, "Толстой Л", AuthorRec{Name: "Толстой Л", LangCode: 1}); err != nil {
			return err
		}
		return PutSeries(tx, "Мир Тьмы", SeriesRec{Ser: "Мир Тьмы", LangCode: 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket([]byte("authors_upper")).Delete(nameIndexPath("Толстой Л")); err != nil {
			return err
		}
		return tx.Bucket([]byte("series_upper")).Delete(nameIndexPath("Мир Тьмы"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	err = st2.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("authors_upper")).Get(nameIndexPath("Толстой Л")) == nil {
			t.Error("drifted author index entry not restored")
		}
		if tx.Bucket([]byte("series_upper")).Get(nameIndexPath("Мир Тьмы")) == nil {
			t.Error("drifted series index entry not restored")
		}
		if Count(tx, "authors") != Count(tx, "authors_upper") || Count(tx, "series") != Count(tx, "series_upper") {
			t.Errorf("counts still drifted: authors %d/%d series %d/%d",
				Count(tx, "authors"), Count(tx, "authors_upper"),
				Count(tx, "series"), Count(tx, "series_upper"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
