package scan

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/inpx"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

const sep = "\x04"

func line(author, genre, title, series, serno, file, size, libid, del, ext, date, lang string) string {
	return strings.Join([]string{author, genre, title, series, serno, file, size, libid, del, ext, date, lang}, sep)
}

func makeInpx(t *testing.T, path, structureInfo string, inps map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if structureInfo != "" {
		w, err := zw.Create("structure.info")
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(structureInfo))
	}
	for n, content := range inps {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func newTestScanner(t *testing.T) (*Scanner, *store.Store, string) {
	t.Helper()
	lib := t.TempDir()
	data := t.TempDir()
	cfg := config.Config{
		DataDir:        data,
		RootLib:        lib,
		TempDir:        data,
		BookExtensions: ".pdf .djvu .fb2 .epub .mobi",
		InpxEnable:     true,
		InpxSkip:       true,
		ZipScan:        true,
		ScanWorkers:    2,
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(st, cfg, log), st, lib
}

func allBooks(t *testing.T, st *store.Store) []store.Book {
	t.Helper()
	var out []store.Book
	err := st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("books")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var b store.Book
			if err := json.Unmarshal(v, &b); err != nil {
				return err
			}
			out = append(out, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func catalogNode(t *testing.T, st *store.Store, path string) (store.CatalogNode, bool) {
	t.Helper()
	var node store.CatalogNode
	var found bool
	err := st.View(func(tx *bolt.Tx) error {
		node, found = store.GetCatalogNode(tx, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return node, found
}

func counterValue(t *testing.T, st *store.Store, name string) int64 {
	t.Helper()
	var c store.Counter
	var found bool
	err := st.View(func(tx *bolt.Tx) error {
		c, found = store.GetCounter(tx, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("counter %s not found", name)
	}
	return c.Value
}

func fileSize(t *testing.T, p string) int64 {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

func sampleInp() string {
	return line("Pushkin,A", "Fantasy", "  Русская сказка  ", "", "0", "skazka", "1024", "", "0", "fb2", "2020-01-01", "ru") + "\n" +
		line("Tolstoy,L", "classic", "Анна Каренина", "ROMAN", "1", "annak", "2048", "", "1", "fb2", "2021-01-01", "ru") + "\n" +
		line("Lewis,C", "fantasy:Fiction", "The Chronicles of Narnia", "Narnia", " 2 ", "narnia", "4096", "", "0", "epub", "1950-01-01", "en") + "\n"
}

func TestProcessEntryRespectsCancel(t *testing.T) {
	s, _, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "list.inp")
	makeInpx(t, inpxPath, "", map[string]string{"book.inp": sampleInp()})
	f, err := inpx.Open(inpxPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	entries, err := f.InpEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no entries in fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	batches := make(chan batch)
	stats := &Stats{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.processEntry(ctx, f, task{InpxAbs: inpxPath, InpxRel: "list.inp"}, entries[0], batches, stats)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("processEntry blocks on sendBatch despite cancelled ctx")
	}
}

func TestScanImport(t *testing.T) {
	s, _, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if err := os.WriteFile(filepath.Join(lib, "loose.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksAdded.Load() != 2 {
		t.Fatalf("BooksAdded = %d, want 2 (one DEL)", stats.BooksAdded.Load())
	}
	if stats.IgnoredFiles.Load() != 1 {
		t.Fatalf("IgnoredFiles = %d, want 1 (loose.txt)", stats.IgnoredFiles.Load())
	}
}

func TestScanSkipsIncompleteDir(t *testing.T) {
	s, st, lib := newTestScanner(t)
	if err := os.WriteFile(filepath.Join(lib, "real.fb2"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	inc := filepath.Join(lib, config.IncompleteDirName)
	if err := os.MkdirAll(filepath.Join(inc, "pieces", "000"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inc, "pieces", "000", "5"), []byte("piece"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inc, "book.fb2"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	makeInpx(t, filepath.Join(inc, "list.inpx"), "", map[string]string{"list.inp": sampleInp()})

	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.FilesTotal.Load() != 1 {
		t.Fatalf("FilesTotal = %d, want 1 (incomplete skipped)", stats.FilesTotal.Load())
	}
	if stats.BooksAdded.Load() != 0 {
		t.Fatalf("BooksAdded = %d, want 0 (inpx inside incomplete must not import)", stats.BooksAdded.Load())
	}
	if stats.BadFiles.Load() != 1 {
		t.Fatalf("BadFiles = %d, want 1 (only real.fb2 parsed)", stats.BadFiles.Load())
	}
	if _, ok := catalogNode(t, st, config.IncompleteDirName); ok {
		t.Fatal("catalog node for incomplete must not exist")
	}
	if pending := FindPendingInpx(st, s.cfg); len(pending) != 0 {
		t.Fatalf("FindPendingInpx = %+v, want empty", pending)
	}
}

func findBook(t *testing.T, st *store.Store, filename string) (store.Book, bool) {
	t.Helper()
	for _, b := range allBooks(t, st) {
		if b.Filename == filename {
			return b, true
		}
	}
	return store.Book{}, false
}

func bucketJSON(t *testing.T, st *store.Store, bucket, key string, out any) bool {
	t.Helper()
	var found bool
	err := st.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket([]byte(bucket)).Get([]byte(key))
		if raw == nil {
			return nil
		}
		found = true
		return json.Unmarshal(raw, out)
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func lookupValue(t *testing.T, st *store.Store, key string) (int64, bool) {
	t.Helper()
	var n int64
	found := bucketJSON(t, st, "lookup", key, &n)
	return n, found
}

func TestScanDetails(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}

	node, ok := catalogNode(t, st, "Books/lib.inpx")
	if !ok || node.CatType != store.CatInpx || node.Size != fileSize(t, inpxPath) {
		t.Fatalf("inpx node = %+v ok=%v", node, ok)
	}
	inpNode, ok := catalogNode(t, st, "Books/lib.inpx/list.inp")
	if !ok || inpNode.CatType != store.CatInpx {
		t.Fatalf("inp node = %+v ok=%v", inpNode, ok)
	}
	zipNode, ok := catalogNode(t, st, "Books/lib.inpx/list.inp/list.zip")
	if !ok || zipNode.CatType != store.CatInp {
		t.Fatalf("zip node = %+v ok=%v", zipNode, ok)
	}

	skazka, ok := findBook(t, st, "skazka.fb2")
	if !ok {
		t.Fatal("skazka.fb2 missing")
	}

	if skazka.Title != "Русская сказка" || skazka.Lang != "Русский" || skazka.LangCode != 1 {
		t.Fatalf("skazka = %+v", skazka)
	}
	if skazka.Filesize != 1024 || skazka.Ext != "fb2" || skazka.Docdate != "2020-01-01" {
		t.Fatalf("skazka fields = %+v", skazka)
	}
	if skazka.Avail != 2 || skazka.CatType != store.CatInp || skazka.Annotated {
		t.Fatalf("skazka state = %+v", skazka)
	}
	if skazka.Path != "Books/lib.inpx/list.inp/list.zip" || skazka.Catalog != skazka.Path {
		t.Fatalf("skazka path = %q catalog = %q", skazka.Path, skazka.Catalog)
	}
	narnia, ok := findBook(t, st, "narnia.epub")
	if !ok || narnia.Lang != "Английский" || narnia.LangCode != 2 || narnia.Filesize != 4096 {
		t.Fatalf("narnia = %+v ok=%v", narnia, ok)
	}
	if _, ok := findBook(t, st, "annak.fb2"); ok {
		t.Fatal("DEL record must not be imported")
	}

	var au store.AuthorRec
	if !bucketJSON(t, st, "authors", "Pushkin A", &au) || au.Name != "Pushkin A" {
		t.Fatal("author 'Pushkin A' missing")
	}
	if !bucketJSON(t, st, "authors", "Lewis C", &au) {
		t.Fatal("author 'Lewis C' missing")
	}
	var gr store.GenreRec
	if !bucketJSON(t, st, "genres", "fantasy", &gr) || gr.Genre != "fantasy" || gr.Subsection != "fantasy" {
		t.Fatalf("genre fantasy = %+v", gr)
	}
	if !bucketJSON(t, st, "genres", "fiction", &gr) {
		t.Fatal("genre fiction missing")
	}
	var se store.SeriesRec
	if !bucketJSON(t, st, "series", "Narnia", &se) || se.Ser != "Narnia" {
		t.Fatalf("series Narnia = %+v", se)
	}
	var sbVal string
	err := st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("series_books")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			if strings.HasPrefix(string(k), "Narnia\x00") {
				sbVal = string(v)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if sbVal != "2" {
		t.Fatalf("series_books Narnia = %q, want 2", sbVal)
	}
	if n, ok := lookupValue(t, st, "A:Pushkin A"); !ok || n != 1 {
		t.Fatalf("lookup A:Pushkin A = %d ok=%v", n, ok)
	}
	if n, ok := lookupValue(t, st, "S:Narnia"); !ok || n != 1 {
		t.Fatalf("lookup S:Narnia = %d ok=%v", n, ok)
	}
	if v := counterValue(t, st, "allbooks"); v != 2 {
		t.Fatalf("allbooks = %d", v)
	}
	if v := counterValue(t, st, "allauthors"); v != 2 {
		t.Fatalf("allauthors = %d", v)
	}
	if v := counterValue(t, st, "allseries"); v != 1 {
		t.Fatalf("allseries = %d", v)
	}
	if v := counterValue(t, st, "allcatalogs"); v < 4 {
		t.Fatalf("allcatalogs = %d", v)
	}
	if v := counterValue(t, st, "allgenres"); v < 10 {
		t.Fatalf("allgenres = %d (fixture must be seeded)", v)
	}
}

func TestScanReskip(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.InpxSkipped.Load() != 1 {
		t.Fatalf("InpxSkipped = %d, want 1", stats.InpxSkipped.Load())
	}
	if stats.InpxProcessed.Load() != 0 || stats.InpSkipped.Load() != 0 {
		t.Fatalf("InpxProcessed = %d, InpSkipped = %d, want 0/0", stats.InpxProcessed.Load(), stats.InpSkipped.Load())
	}
	if stats.BooksAdded.Load() != 0 || stats.BooksUnchanged.Load() != 2 || stats.BooksDeleted.Load() != 0 {
		t.Fatalf("added/unchanged/deleted = %d/%d/%d, want 0/2/0",
			stats.BooksAdded.Load(), stats.BooksUnchanged.Load(), stats.BooksDeleted.Load())
	}
	for _, b := range allBooks(t, st) {
		if b.Avail != 2 {
			t.Fatalf("book %s avail = %d after reskip, want 2", b.Filename, b.Avail)
		}
	}
}

func TestScanInpxChanged(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}

	newLine := line("Dostoevsky,F", "testgenre", "Преступление и наказание", "", "0", "brity", "8192", "", "0", "fb2", "1866-01-01", "ru")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp() + newLine + "\n"})
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.InpxProcessed.Load() != 1 || stats.InpxSkipped.Load() != 0 {
		t.Fatalf("processed/skipped = %d/%d, want 1/0", stats.InpxProcessed.Load(), stats.InpxSkipped.Load())
	}
	if stats.BooksAdded.Load() != 1 || stats.BooksUnchanged.Load() != 2 || stats.BooksDeleted.Load() != 0 {
		t.Fatalf("added/unchanged/deleted = %d/%d/%d, want 1/2/0",
			stats.BooksAdded.Load(), stats.BooksUnchanged.Load(), stats.BooksDeleted.Load())
	}
	b, ok := findBook(t, st, "brity.fb2")
	if !ok || b.Avail != 2 || b.Title != "Преступление и наказание" {
		t.Fatalf("brity.fb2 = %+v ok=%v", b, ok)
	}
	if v := counterValue(t, st, "allbooks"); v != 3 {
		t.Fatalf("allbooks = %d, want 3", v)
	}
}

func TestScanLogicalDelete(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	content := sampleInp()
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": content})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(inpxPath); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksDeleted.Load() != 2 {
		t.Fatalf("BooksDeleted = %d, want 2", stats.BooksDeleted.Load())
	}
	for _, b := range allBooks(t, st) {
		if b.Avail != 0 {
			t.Fatalf("book %s avail = %d after removal, want 0", b.Filename, b.Avail)
		}
	}
	if v := counterValue(t, st, "allbooks"); v != 0 {
		t.Fatalf("allbooks = %d, want 0 (counter counts live books only)", v)
	}

	makeInpx(t, inpxPath, "", map[string]string{"list.inp": content})
	stats, err = s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksDeleted.Load() != 0 || stats.BooksAdded.Load() != 0 || stats.BooksUnchanged.Load() != 2 {
		t.Fatalf("added/unchanged/deleted = %d/%d/%d, want 0/2/0",
			stats.BooksAdded.Load(), stats.BooksUnchanged.Load(), stats.BooksDeleted.Load())
	}
	for _, b := range allBooks(t, st) {
		if b.Avail != 2 {
			t.Fatalf("book %s avail = %d after restore, want 2", b.Filename, b.Avail)
		}
	}
	if v := counterValue(t, st, "allbooks"); v != 2 {
		t.Fatalf("allbooks = %d, want 2 after restore", v)
	}
}

func reindexSearch(t *testing.T, st *store.Store) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		_, err := search.Reindex(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func searchTitles(t *testing.T, st *store.Store, kind search.Kind, terms string) []store.Book {
	t.Helper()
	var books []store.Book
	err := st.View(func(tx *bolt.Tx) error {
		var err error
		books, _, _, err = search.SearchBooksPage(tx, kind, terms, 1, 60)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return books
}

func authorTitles(t *testing.T, st *store.Store, name string) []store.Book {
	t.Helper()
	var books []store.Book
	err := st.View(func(tx *bolt.Tx) error {
		var err error
		books, _, _, err = search.SearchAuthorPage(tx, name, 1, 60)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return books
}

func genreTitles(t *testing.T, st *store.Store, genre string) []store.Book {
	t.Helper()
	var books []store.Book
	err := st.View(func(tx *bolt.Tx) error {
		var err error
		books, _, _, err = search.SearchGenrePage(tx, genre, 1, 60)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return books
}

func minimalFB2() []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.org/xmls/fictionbook/2.1">
<description>
<title-info>
<book-title>Тестовая книга</book-title>
<author><first-name>Тест</first-name><last-name>Тестович</last-name></author>
<lang>ru</lang>
<genre>test</genre>
</title-info>
</description>
<body/>
</FictionBook>`)
}

func TestScanDeleteHidesFromSearch(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	reindexSearch(t, st)

	if n := len(searchTitles(t, st, search.KindContains, "СКАЗКА")); n != 1 {
		t.Fatalf("skazka hits before delete = %d, want 1", n)
	}
	if n := len(authorTitles(t, st, "Pushkin A")); n != 1 {
		t.Fatalf("author hits before delete = %d, want 1", n)
	}
	if n := len(genreTitles(t, st, "fantasy")); n != 2 {
		t.Fatalf("genre hits before delete = %d, want 2", n)
	}
	if n := len(searchTitles(t, st, search.KindContains, "")); n != 2 {
		t.Fatalf("all-books hits before delete = %d, want 2", n)
	}

	if err := os.Remove(inpxPath); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksDeleted.Load() != 2 {
		t.Fatalf("BooksDeleted = %d, want 2", stats.BooksDeleted.Load())
	}
	for _, b := range allBooks(t, st) {
		if b.Avail != 0 {
			t.Fatalf("book %s avail = %d after delete, want 0", b.Filename, b.Avail)
		}
	}
	if n := len(searchTitles(t, st, search.KindContains, "СКАЗКА")); n != 0 {
		t.Fatalf("deleted book still in contains search: %d hits", n)
	}
	if n := len(authorTitles(t, st, "Pushkin A")); n != 0 {
		t.Fatalf("deleted book still in author page: %d hits", n)
	}
	if n := len(genreTitles(t, st, "fantasy")); n != 0 {
		t.Fatalf("deleted books still in genre page: %d hits", n)
	}
	if n := len(searchTitles(t, st, search.KindContains, "")); n != 0 {
		t.Fatalf("deleted books still on all-books page: %d hits", n)
	}
}

func TestScanReviveReturnsToSearch(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	reindexSearch(t, st)

	if err := os.Remove(inpxPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(searchTitles(t, st, search.KindContains, "СКАЗКА")); n != 0 {
		t.Fatalf("deleted book still in search: %d hits", n)
	}

	revived := strings.Replace(sampleInp(), "  Русская сказка  ", "  Русская сказка том первый  ", 1)
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": revived})
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksUnchanged.Load() != 2 || stats.BooksDeleted.Load() != 0 {
		t.Fatalf("unchanged/deleted = %d/%d, want 2/0", stats.BooksUnchanged.Load(), stats.BooksDeleted.Load())
	}
	for _, b := range allBooks(t, st) {
		if b.Avail != 2 {
			t.Fatalf("book %s avail = %d after revive, want 2", b.Filename, b.Avail)
		}
	}
	if n := len(searchTitles(t, st, search.KindContains, "СКАЗКА")); n != 1 {
		t.Fatalf("revived book missing from contains search: %d hits", n)
	}
	if n := len(searchTitles(t, st, search.KindContains, "")); n != 2 {
		t.Fatalf("revived books missing from all-books page: %d hits", n)
	}
	if n := len(authorTitles(t, st, "Lewis C")); n != 1 {
		t.Fatalf("revived book missing from author page: %d hits", n)
	}
}

func TestScanFallbackReviveKeepsSearch(t *testing.T) {
	s, st, lib := newTestScanner(t)
	bookPath := filepath.Join(lib, "Books", "fallback.fb2")
	if err := os.MkdirAll(filepath.Dir(bookPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bookPath, minimalFB2(), 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksAdded.Load() != 1 {
		t.Fatalf("BooksAdded = %d, want 1", stats.BooksAdded.Load())
	}
	reindexSearch(t, st)
	if n := len(searchTitles(t, st, search.KindContains, "ТЕСТОВАЯ")); n != 1 {
		t.Fatalf("hits before delete = %d, want 1", n)
	}

	if err := os.Remove(bookPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(searchTitles(t, st, search.KindContains, "ТЕСТОВАЯ")); n != 0 {
		t.Fatalf("deleted book still in search: %d hits", n)
	}

	if err := os.WriteFile(bookPath, minimalFB2(), 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksUnchanged.Load() != 1 || stats.BooksDeleted.Load() != 0 {
		t.Fatalf("unchanged/deleted = %d/%d, want 1/0", stats.BooksUnchanged.Load(), stats.BooksDeleted.Load())
	}
	if n := len(searchTitles(t, st, search.KindContains, "ТЕСТОВАЯ")); n != 1 {
		t.Fatalf("revived book missing from search: %d hits", n)
	}
}

func TestScanCorruptEntryNoStampRetry(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	content := sampleInp()
	for i := 0; i < 300; i++ {
		content += line("Author", "testgenre", fmt.Sprintf("Book %d", i), "", "0", fmt.Sprintf("file%d", i), "1024", "", "0", "fb2", "2020-01-01", "ru") + "\n"
	}
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": content})
	raw, err := os.ReadFile(inpxPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 500 {
		t.Fatalf("fixture too small: %d", len(raw))
	}
	// Локальный заголовок "list.inp" занимает 30+8 байт; ломаем байт внутри
	// сжатого потока → ParseEntry вернёт ошибку чтения.
	raw[138] ^= 0xFF
	if err := os.WriteFile(inpxPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	entryRel := "Books/lib.inpx/list.inp"
	hasStamp := func() bool {
		t.Helper()
		var ok bool
		if err := st.View(func(tx *bolt.Tx) error {
			_, ok = store.GetStamp(tx, entryRel)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BadFiles.Load() != 1 || stats.InpProcessed.Load() != 1 {
		t.Fatalf("bad/processed = %d/%d, want 1/1", stats.BadFiles.Load(), stats.InpProcessed.Load())
	}
	if hasStamp() {
		t.Fatal("entry stamped despite parse error (BUG-73)")
	}

	// Без stamp'а entry обязан быть обработан повторно: файловый пропуск по
	// «грязной» ноде (.inp узел с сентинельным размером) не должен его проглотить.
	stats2, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2.InpxSkipped.Load() != 0 || stats2.InpProcessed.Load() != 1 {
		t.Fatalf("skipped/processed = %d/%d, want 0/1", stats2.InpxSkipped.Load(), stats2.InpProcessed.Load())
	}

	// Файл починен → entry полностью импортируется и штампуется.
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": content})
	stats3, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats3.BadFiles.Load() != 0 {
		t.Fatalf("bad after repair = %d, want 0", stats3.BadFiles.Load())
	}
	if !hasStamp() {
		t.Fatal("entry not stamped after successful import")
	}

	// Нода .inp чинится kindNode-батчем; следующий скан пропускает файл целиком.
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	stats4, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats4.InpxSkipped.Load() != 1 || stats4.InpProcessed.Load() != 0 {
		t.Fatalf("skipped/processed = %d/%d, want 1/0", stats4.InpxSkipped.Load(), stats4.InpProcessed.Load())
	}
}

func lineFolder(author, genre, title, series, serno, file, size, libid, del, ext, date, lang, folder string) string {
	return line(author, genre, title, series, serno, file, size, libid, del, ext, date, lang) + sep + folder
}

// BUG-93: INPX с FOLDERS и пустым/«грязным» FOLDER больше не даёт
// хвостовой слэш или «//» в каталоге книги — путь нормализуется.
func TestScanInpxFolderPathsClean(t *testing.T) {
	s, st, lib := newTestScanner(t)
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	structure := "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;FOLDER"
	content := lineFolder("Pushkin,A", "Fantasy", "Пустая папка", "", "0", "empty", "1024", "", "0", "fb2", "2020-01-01", "ru", "") + "\n" +
		lineFolder("Tolstoy,L", "classic", "Подпапка", "S", "1", "sub", "2048", "", "0", "fb2", "2021-01-01", "ru", "sub") + "\n" +
		lineFolder("Lewis,C", "fantasy", "Хвостовой слэш", "S", "2", "trail", "512", "", "0", "epub", "1950-01-01", "en", "trail/") + "\n"
	makeInpx(t, inpxPath, structure, map[string]string{"list.inp": content})

	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}

	entryRel := "Books/lib.inpx/list.inp"
	for _, want := range []struct{ file, cat string }{
		{"empty.fb2", entryRel},
		{"sub.fb2", entryRel + "/sub"},
		{"trail.epub", entryRel + "/trail"},
	} {
		b, ok := findBook(t, st, want.file)
		if !ok {
			t.Fatalf("book %s not imported", want.file)
		}
		if b.Catalog != want.cat {
			t.Errorf("book %s Catalog = %q, want %q", want.file, b.Catalog, want.cat)
		}
		if b.Path != want.cat {
			t.Errorf("book %s Path = %q, want %q", want.file, b.Path, want.cat)
		}
		if _, ok := catalogNode(t, st, want.cat); !ok {
			t.Errorf("catalog node %q missing", want.cat)
		}
		// Книга должна быть достижима из ленты своего узла каталога
		// (catalogBooks ищет cat_books по префиксу catPath+"\x00").
		prefix := []byte(want.cat + "\x00" + string(store.UIDKey(b.UID)))
		found := false
		if err := st.View(func(tx *bolt.Tx) error {
			found = tx.Bucket([]byte("cat_books")).Get(prefix) != nil
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !found {
			t.Errorf("book %s unreachable from catalog node %q", want.file, want.cat)
		}
	}

	err := st.View(func(tx *bolt.Tx) error {
		for _, bucket := range []string{"uidmap", "cat_books"} {
			c := tx.Bucket([]byte(bucket)).Cursor()
			for k, _ := c.First(); k != nil; k, _ = c.Next() {
				if strings.Contains(string(k), "//") || strings.HasSuffix(string(k), "/") {
					t.Errorf("dirty %s key %q", bucket, k)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
