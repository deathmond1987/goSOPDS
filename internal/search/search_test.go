package search

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func seedBooks(t *testing.T, st *store.Store, titles []string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		for i, title := range titles {
			b := store.Book{
				UID:          uint64(i + 1),
				Title:        title,
				Filename:     fmt.Sprintf("book%d.fb2", i+1),
				Path:         fmt.Sprintf("cat%d/book%d.fb2", i+1, i+1),
				Ext:          "fb2",
				Docdate:      fmt.Sprintf("20%02d-0%d-01", 10+i%10, 1+i%9),
				LangCode:     langCodeOf(title),
				CatType:      store.CatInp,
				Avail:        2,
				Registerdate: "2026-12-11T00:00:00Z",
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := IndexBook(tx, b.UID, title, b.Docdate, b.Avail); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func allBooks(t *testing.T, st *store.Store) []store.Book {
	t.Helper()
	var out []store.Book
	st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("books")).Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			b, ok := store.GetBook(tx, parseUID(t, k))
			if !ok {
				t.Fatalf("bad book key %q", k)
			}
			out = append(out, b)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

func parseUID(t *testing.T, k []byte) uint64 {
	t.Helper()
	var uid uint64
	if _, err := fmt.Sscanf(string(k), "%020d", &uid); err != nil {
		t.Fatalf("bad uid %q: %v", k, err)
	}
	return uid
}

func bruteForce(t *testing.T, st *store.Store, kind Kind, terms string) []uint64 {
	t.Helper()
	q := strings.ToUpper(terms)
	var out []store.Book
	for _, b := range allBooks(t, st) {
		if matchKind(kind, SearchTitle(b.Title), q) {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := SearchTitle(out[i].Title), SearchTitle(out[j].Title)
		if si != sj {
			return si < sj
		}
		if out[i].Docdate != out[j].Docdate {
			return out[i].Docdate > out[j].Docdate
		}
		return out[i].UID < out[j].UID
	})
	uids := make([]uint64, 0, len(out))
	for _, b := range out {
		uids = append(uids, b.UID)
	}
	return uids
}

func uidsOf(books []store.Book) []uint64 {
	out := make([]uint64, 0, len(books))
	for _, b := range books {
		out = append(out, b.UID)
	}
	return out
}

var parityTitles = []string{
	"Мастер и Маргарита",
	"мастер и маргарита",
	"МАСТЕРСКАЯ",
	"Марс",
	"Преступление и наказание",
	"1984",
	"Ёж",
	"Ё",
	"The Hobbit",
	"the little prince",
	"Harry Potter и философский камень",
	"Собачье сердце",
	"Звезда ★",
	"★Игра",
	"Мастер и Маргарита",
	"Аба-ба-ба",
	"аба",
	"Тихий Дон",
	"20020: грядущие Generation",
	"Война и мир",
	"Игра Престолов",
	"йцукен",
	"XYZ 123 abc",
	"",
}

func TestSearchParity(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, parityTitles)
	queries := []string{
		"мастер", "МАСТЕР", "маргарита", "и мар", "астер иMarg", "преступление",
		"Ё", "ЁЖ", "the", "hobbit", "1984", "2002", "★", "звезда", "АБА", "аба",
		"xyz", "йцукен", "мастерская", "Тихий", "война", "иг", "zzz", "марс",
		"", "Мастер и Маргарита", "мастер и маргарита", "MASTER",
	}
	for _, kind := range []Kind{KindContains, KindPrefix, KindExact} {
		for _, q := range queries {
			var got []uint64
			err := st.View(func(tx *bolt.Tx) error {
				books, err := SearchBooks(tx, kind, q)
				got = uidsOf(books)
				return err
			})
			if err != nil {
				t.Fatalf("kind=%d q=%q: %v", kind, q, err)
			}
			want := bruteForce(t, st, kind, q)
			if len(got) != len(want) {
				t.Errorf("kind=%d q=%q: got %v want %v", kind, q, got, want)
				continue
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("kind=%d q=%q: got %v want %v", kind, q, got, want)
					break
				}
			}
		}
	}
}

func TestSearchTitle(t *testing.T) {
	if got := SearchTitle("мастер"); got != "МАСТЕР" {
		t.Errorf("upper: %q", got)
	}
	long := strings.Repeat("я", 600)
	if got := len([]rune(SearchTitle(long))); got != 512 {
		t.Errorf("truncate: %d", got)
	}
	if got := SearchTitle(""); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestTrigrams(t *testing.T) {
	got := Trigrams("МАСТЕР")
	want := []string{"АСТ", "МАС", "СТЕ", "ТЕР"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v want %v", got, want)
	}
	got = Trigrams("абаба")
	want = []string{"аба", "баб"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("dedup: got %v want %v", got, want)
	}
	if Trigrams("МА") != nil {
		t.Error("short should be nil")
	}
}

func TestMultiChunk(t *testing.T) {
	old := chunkUIDs
	chunkUIDs = 4
	defer func() { chunkUIDs = old }()
	st := newTestStore(t)
	titles := make([]string, 10)
	for i := range titles {
		titles[i] = fmt.Sprintf("маргарита №%d", i+1)
	}
	seedBooks(t, st, titles)
	err := st.View(func(tx *bolt.Tx) error {
		chunks := 0
		c := tx.Bucket([]byte("tok")).Cursor()
		for k, _ := c.Seek([]byte("МАР\x00")); k != nil && strings.HasPrefix(string(k), "МАР\x00"); k, _ = c.Next() {
			if len(k) > 4 {
				chunks++
			}
		}
		if chunks < 3 {
			t.Errorf("chunks=%d want >=3", chunks)
		}
		books, err := SearchBooks(tx, KindContains, "маргарита")
		if err != nil {
			return err
		}
		if len(books) != 10 {
			t.Errorf("got %d want 10", len(books))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFacetGroups(t *testing.T) {
	st := newTestStore(t)
	titles := []string{
		"МАСТЕР и Маргарита", "Мастерская", "Марс", "МА", "М",
		"Преступление и наказание", "Пиковая дама",
		"The Hobbit", "1984", "★Игра", "МАСТЕРСТВО", "МАСТЕР",
		"МАСТЕРиМаргарита", "Мarse", "Мария",
	}
	seedBooks(t, st, titles)
	cases := []struct {
		lang  int
		chars string
	}{
		{1, ""}, {1, "М"}, {1, "МА"}, {1, "МАС"}, {1, "МАСТЕРС"},
		{1, "МАСТЕР"}, {1, "П"}, {1, "МАР"}, {2, ""}, {3, ""}, {9, ""},
	}
	for _, tc := range cases {
		var got []FacetGroup
		err := st.View(func(tx *bolt.Tx) error {
			var err error
			got, err = FacetGroups(tx, tc.lang, tc.chars)
			return err
		})
		if err != nil {
			t.Fatalf("lang=%d chars=%q: %v", tc.lang, tc.chars, err)
		}
		level := len([]rune(tc.chars)) + 1
		want := map[string]int{}
		for _, title := range titles {
			stTitle := SearchTitle(title)
			if langCodeOf(stTitle) != tc.lang || !strings.HasPrefix(stTitle, tc.chars) {
				continue
			}
			sr := []rune(stTitle)
			end := level
			if end > len(sr) {
				end = len(sr)
			}
			want[string(sr[:end])]++
		}
		gotMap := map[string]int{}
		for _, g := range got {
			gotMap[g.Key] = g.Count
		}
		if len(gotMap) != len(want) {
			t.Errorf("lang=%d chars=%q: got %v want %v", tc.lang, tc.chars, gotMap, want)
			continue
		}
		for k, v := range want {
			if gotMap[k] != v {
				t.Errorf("lang=%d chars=%q: group %q got %d want %d", tc.lang, tc.chars, k, gotMap[k], v)
			}
		}
	}
}

func TestFacetGroupsCaseInsensitive(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{
		"Мастер и Маргарита", "МАРС", "марс", "Война и мир", "Мастерство", "The Hobbit", "1984",
	})
	cases := []struct {
		lang  int
		chars string
		want  int
	}{
		{1, "", 2}, {1, "м", 1}, {1, "М", 1}, {1, "ма", 2}, {1, "МА", 2}, {1, "мА", 2},
		{1, "мас", 1}, {1, "МАСТЕРС", 1}, {1, "в", 1}, {1, "ВОЙНА И МИ", 1},
		{1, "The", 0}, {2, "the", 1}, {2, "THE", 1}, {3, "", 1}, {9, "", 0},
	}
	for _, tc := range cases {
		got := facetGroupsOf(t, st, tc.lang, tc.chars)
		if len(got) != tc.want {
			t.Errorf("lang=%d chars=%q: got %d groups %v, want %d", tc.lang, tc.chars, len(got), got, tc.want)
		}
		up := strings.ToUpper(tc.chars)
		if up == tc.chars {
			continue
		}
		gotUp := facetGroupsOf(t, st, tc.lang, up)
		if !reflect.DeepEqual(got, gotUp) {
			t.Errorf("lang=%d chars=%q: %v != upper %v", tc.lang, tc.chars, got, gotUp)
		}
	}
}

func facetGroupsOf(t *testing.T, st *store.Store, lang int, chars string) []FacetGroup {
	t.Helper()
	var got []FacetGroup
	if err := st.View(func(tx *bolt.Tx) error {
		var err error
		got, err = FacetGroups(tx, lang, chars)
		return err
	}); err != nil {
		t.Fatalf("lang=%d chars=%q: %v", lang, chars, err)
	}
	return got
}

func TestReindexIdempotent(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, parityTitles[:12])
	before := map[Kind][]uint64{}
	for _, kind := range []Kind{KindContains, KindPrefix, KindExact} {
		st.View(func(tx *bolt.Tx) error {
			books, err := SearchBooks(tx, kind, "мастер")
			before[kind] = uidsOf(books)
			return err
		})
	}
	var stats1, stats2 ReindexStats
	err := st.Update(func(tx *bolt.Tx) error {
		var err error
		stats1, err = Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		var err error
		stats2, err = Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats1 != stats2 {
		t.Errorf("stats drift: %+v vs %+v", stats1, stats2)
	}
	if stats1.Books != 12 {
		t.Errorf("books=%d want 12", stats1.Books)
	}
	for _, kind := range []Kind{KindContains, KindPrefix, KindExact} {
		var after []uint64
		st.View(func(tx *bolt.Tx) error {
			books, err := SearchBooks(tx, kind, "мастер")
			after = uidsOf(books)
			return err
		})
		if strings.Join(uids(after), ",") != strings.Join(uids(before[kind]), ",") {
			t.Errorf("kind=%d: reindex changed results %v vs %v", kind, after, before[kind])
		}
	}
}

func uids(in []uint64) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		out = append(out, fmt.Sprint(v))
	}
	return out
}

func TestSortOrder(t *testing.T) {
	st := newTestStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, b := range []store.Book{
			{UID: 1, Title: "Одинаковое", Docdate: "2020-01-01", Avail: 2},
			{UID: 2, Title: "одинаковое", Docdate: "2021-05-05", Avail: 2},
			{UID: 3, Title: "Якорь", Docdate: "2019-12-31", Avail: 2},
		} {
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
	var got []uint64
	st.View(func(tx *bolt.Tx) error {
		books, err := SearchBooks(tx, KindContains, "один")
		got = uidsOf(books)
		return err
	})
	want := []uint64{2, 1}
	if strings.Join(uids(got), ",") != strings.Join(uids(want), ",") {
		t.Errorf("sort: got %v want %v", got, want)
	}
}

func TestM2MSearch(t *testing.T) {
	st := newTestStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		for _, b := range []store.Book{
			{UID: 1, Title: "Война и мир", Docdate: "2020-01-01", Avail: 2},
			{UID: 2, Title: "Анна Каренина", Docdate: "2021-01-01", Avail: 2},
			{UID: 3, Title: "Воскресение", Docdate: "2019-01-01", Avail: 2},
		} {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		links := [][2]string{
			{"author_books", "Толстой Л.Н.\x00000000000000000001"},
			{"author_books", "Толстой Л.Н.\x00000000000000000002"},
			{"author_books", "Толстой Л.Н.\x00000000000000000003"},
			{"genre_books", "классика\x00000000000000000001"},
			{"series_books", "Собраие сочинений\x00000000000000000002"},
			{"series_books", "Собраие сочинений\x00000000000000000001"},
		}
		for _, l := range links {
			if err := tx.Bucket([]byte(l[0])).Put([]byte(l[1]), []byte{}); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("series_books")).Put([]byte("Собраие сочинений\x00000000000000000002"), []byte("5")); err != nil {
			return err
		}
		if err := tx.Bucket([]byte("series_books")).Put([]byte("Собраие сочинений\x00000000000000000001"), []byte("1")); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var authors, genre, series []uint64
	err = st.View(func(tx *bolt.Tx) error {
		var err error
		b, err := SearchBooksByAuthor(tx, "Толстой Л.Н.")
		authors = uidsOf(b)
		if err != nil {
			return err
		}
		b, err = SearchBooksByGenre(tx, "классика")
		genre = uidsOf(b)
		if err != nil {
			return err
		}
		b, err = SearchBooksBySeries(tx, "Собраие сочинений")
		series = uidsOf(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(uids(authors), ",") != "2,1,3" {
		t.Errorf("authors: %v", authors)
	}
	if strings.Join(uids(genre), ",") != "1" {
		t.Errorf("genre: %v", genre)
	}
	if strings.Join(uids(series), ",") != "1,2" {
		t.Errorf("series (serno asc): %v", series)
	}
}

func TestSearchBooksPageScale(t *testing.T) {
	st := newTestStore(t)
	const n = 10000
	titles := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		titles = append(titles, fmt.Sprintf("Книга %05d", i))
	}
	seedBooks(t, st, titles)
	err := st.Update(func(tx *bolt.Tx) error {
		if err := store.PutCounter(tx, "allbooks", n); err != nil {
			return err
		}
		b, ok := store.GetBook(tx, 50)
		if !ok {
			return fmt.Errorf("book 50 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	st.View(func(tx *bolt.Tx) error {
		books, total, page, err := SearchBooksPage(tx, KindContains, "", 2, 100)
		if err != nil {
			return err
		}
		if total != n || page != 2 || len(books) != 100 {
			t.Fatalf("empty page 2: total=%d page=%d len=%d", total, page, len(books))
		}
		for _, b := range books {
			if b.UID == 50 {
				t.Fatal("unavailable book in page")
			}
		}
		if books[0].UID != 102 {
			t.Fatalf("first uid = %d, want 102", books[0].UID)
		}
		_, total, page, err = SearchBooksPage(tx, KindContains, "", 999, 100)
		if err != nil {
			return err
		}
		if total != n || page != 100 {
			t.Fatalf("clamp: total=%d page=%d", total, page)
		}
		books, total, _, err = SearchBooksPage(tx, KindContains, "книга 00042", 1, 100)
		if err != nil {
			return err
		}
		if total != 1 || len(books) != 1 || books[0].UID != 42 {
			t.Fatalf("candidate path: total=%d books=%v", total, uidsOf(books))
		}
		books, total, _, err = SearchBooksPage(tx, KindContains, "книга", 1, 100)
		if err != nil {
			return err
		}
		if total != n-1 || len(books) != 100 {
			t.Fatalf("contains: total=%d len=%d", total, len(books))
		}
		return nil
	})
}

func TestSearchBooksByAuthorStraySpace(t *testing.T) {
	st := newTestStore(t)
	name := " СБУ УМВД"
	err := st.Update(func(tx *bolt.Tx) error {
		b := store.Book{
			UID:          1,
			Title:        "Отчёт",
			Filename:     "report.fb2",
			Path:         "cat/report.fb2",
			Ext:          "fb2",
			Docdate:      "2020-01-01",
			LangCode:     9,
			CatType:      store.CatInp,
			Avail:        2,
			Registerdate: "2026-12-11T00:00:00Z",
		}
		if err := store.PutBook(tx, b); err != nil {
			return err
		}
		rec := fmt.Sprintf(`{"name":%q,"lang_code":9}`, name)
		if err := tx.Bucket([]byte("authors")).Put([]byte(name), []byte(rec)); err != nil {
			return err
		}
		key := name + "\x00" + string(store.UIDKey(1))
		return tx.Bucket([]byte("author_books")).Put([]byte(key), []byte{})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"СБУ УМВД", " СБУ УМВД", "  СБУ УМВД  ", "сбу умвд"} {
		var n int
		err := st.View(func(tx *bolt.Tx) error {
			books, err := SearchBooksByAuthor(tx, q)
			if err != nil {
				return err
			}
			n = len(books)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("query %q: want 1 book, got %d", q, n)
		}
	}
	err = st.View(func(tx *bolt.Tx) error {
		books, err := SearchBooksByAuthor(tx, "Другой автор")
		if err != nil {
			return err
		}
		if len(books) != 0 {
			t.Fatalf("unknown author: want 0 books, got %d", len(books))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllBooksPage(t *testing.T) {
	st := newTestStore(t)
	const n = 250
	titles := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		titles = append(titles, fmt.Sprintf("Книга %05d", i))
	}
	seedBooks(t, st, titles)
	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 150)
		if !ok {
			return fmt.Errorf("book 150 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	st.View(func(tx *bolt.Tx) error {
		books, total, page, err := AllBooksPage(tx, 1, 100)
		if err != nil {
			return err
		}
		if total != n || page != 1 || len(books) != 100 {
			t.Fatalf("page 1: total=%d page=%d len=%d", total, page, len(books))
		}
		books, _, _, err = AllBooksPage(tx, 2, 100)
		if err != nil {
			return err
		}
		var hasUnavailable bool
		for _, b := range books {
			if b.UID == 150 {
				hasUnavailable = true
			}
		}
		if !hasUnavailable {
			t.Fatal("unavailable book missing from admin page 2")
		}
		_, _, page, err = AllBooksPage(tx, 999, 100)
		if err != nil {
			return err
		}
		if page != 3 {
			t.Fatalf("clamp page = %d", page)
		}
		books, _, _, err = AllBooksPage(tx, 3, 100)
		if err != nil {
			return err
		}
		if len(books) != 50 {
			t.Fatalf("last page len = %d", len(books))
		}
		_, total, _, err = SearchBooksPageForAdmin(tx, KindContains, "", 1, 300)
		if err != nil {
			return err
		}
		if total != n {
			t.Fatalf("admin empty total = %d", total)
		}
		_, total, _, err = SearchBooksPage(tx, KindContains, "", 1, 300)
		if err != nil {
			return err
		}
		if total != n-1 {
			t.Fatalf("public empty total = %d", total)
		}
		return nil
	})
}

func TestSearchBooksPageForAdminIncludesUnavailable(t *testing.T) {
	st := newTestStore(t)
	seedBooks(t, st, []string{"Война и мир", "Война и мир 2", "Марс", "Война и мир 3"})
	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 2)
		if !ok {
			return fmt.Errorf("book 2 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	st.View(func(tx *bolt.Tx) error {
		books, total, _, err := SearchBooksPageForAdmin(tx, KindContains, "война", 1, 10)
		if err != nil {
			return err
		}
		if total != 3 || len(books) != 3 {
			t.Fatalf("admin: total=%d len=%d", total, len(books))
		}
		books, total, _, err = SearchBooksPage(tx, KindContains, "война", 1, 10)
		if err != nil {
			return err
		}
		if total != 2 || len(books) != 2 {
			t.Fatalf("public: total=%d len=%d", total, len(books))
		}
		return nil
	})
}
