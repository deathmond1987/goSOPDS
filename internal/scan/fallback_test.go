package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func lookupUIDOK(t *testing.T, s *Scanner, st *store.Store, identity string) bool {
	t.Helper()
	var ok bool
	if err := st.View(func(tx *bolt.Tx) error {
		_, o := s.st.LookupUID(tx, identity)
		ok = o
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestScanFallbackFiles(t *testing.T) {
	s, st, lib := newTestScanner(t)
	s.cfg.InpxEnable = false
	copyFile(t, "../bookmeta/testdata/262001.fb2", filepath.Join(lib, "262001.fb2"))
	copyFile(t, "../bookmeta/testdata/badfile.fb2", filepath.Join(lib, "badfile.fb2"))
	if err := os.MkdirAll(filepath.Join(lib, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, "../bookmeta/testdata/robin_cook.mobi", filepath.Join(lib, "sub", "robin_cook.mobi"))
	if err := os.WriteFile(filepath.Join(lib, "sub", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksAdded.Load() != 2 || stats.BadFiles.Load() != 1 || stats.IgnoredFiles.Load() != 1 {
		t.Fatalf("stats: added=%d bad=%d ignored=%d", stats.BooksAdded.Load(), stats.BadFiles.Load(), stats.IgnoredFiles.Load())
	}
	books := allBooks(t, st)
	if len(books) != 2 {
		t.Fatalf("books: %d", len(books))
	}
	var mobi *store.Book
	for i := range books {
		if books[i].Title == "Vector" {
			mobi = &books[i]
		}
	}
	if mobi == nil {
		t.Fatal("mobi book not found")
	}
	if mobi.Path != "sub" || mobi.Catalog != "sub" || mobi.Ext != "mobi" || mobi.Docdate != "2011-11-20" {
		t.Errorf("mobi book: %+v", mobi)
	}
	if mobi.CatType != store.CatNormal {
		t.Errorf("cat type: %d", mobi.CatType)
	}
	if len(mobi.Authors) != 1 || mobi.Authors[0] != "Cook Robin" {
		t.Errorf("authors: %v", mobi.Authors)
	}
	if !lookupUIDOK(t, s, st, "sub/robin_cook.mobi") {
		t.Error("uid identity missing")
	}
	if node, ok := catalogNode(t, st, "sub"); !ok || node.CatType != store.CatNormal {
		t.Errorf("catalog node sub: %+v ok=%v", node, ok)
	}
	stats2, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2.BooksAdded.Load() != 0 || stats2.BooksUnchanged.Load() != 2 {
		t.Errorf("rescan: added=%d unchanged=%d", stats2.BooksAdded.Load(), stats2.BooksUnchanged.Load())
	}
	if err := os.Remove(filepath.Join(lib, "sub", "robin_cook.mobi")); err != nil {
		t.Fatal(err)
	}
	stats3, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats3.BooksDeleted.Load() != 1 {
		t.Errorf("deleted: %d", stats3.BooksDeleted.Load())
	}
}

func TestScanFallbackZip(t *testing.T) {
	s, st, lib := newTestScanner(t)
	s.cfg.InpxEnable = false
	s.cfg.ZipScan = true
	copyFile(t, "../bookmeta/testdata/books.zip", filepath.Join(lib, "books.zip"))
	copyFile(t, "../bookmeta/testdata/badfile.zip", filepath.Join(lib, "badfile.zip"))
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksAdded.Load() != 3 || stats.BadArchives.Load() != 1 || stats.ArchivesScanned.Load() != 1 {
		t.Fatalf("stats: added=%d bad=%d scanned=%d", stats.BooksAdded.Load(), stats.BadArchives.Load(), stats.ArchivesScanned.Load())
	}
	var badNode, goodNode bool
	if err := st.View(func(tx *bolt.Tx) error {
		_, badNode = store.GetCatalogNode(tx, "badfile.zip")
		_, goodNode = store.GetCatalogNode(tx, "books.zip")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if badNode {
		t.Fatal("orphan catalog node for bad archive")
	}
	if !goodNode {
		t.Fatal("missing catalog node for valid archive")
	}
	books := allBooks(t, st)
	if len(books) != 3 {
		t.Fatalf("books: %d", len(books))
	}
	for _, b := range books {
		if b.Path != "books.zip" || b.Catalog != "books.zip" || b.CatType != store.CatZip {
			t.Errorf("book: %+v", b)
		}
		if !lookupUIDOK(t, s, st, "books.zip/"+b.Filename) {
			t.Errorf("uid identity missing for %s", b.Filename)
		}
	}
	node, ok := catalogNode(t, st, "books.zip")
	if !ok || node.CatType != store.CatZip || node.Size != fileSize(t, filepath.Join(lib, "books.zip")) {
		t.Errorf("zip node: %+v ok=%v", node, ok)
	}
	stats2, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2.ArchivesSkipped.Load() != 1 || stats2.BooksUnchanged.Load() != 3 || stats2.BooksAdded.Load() != 0 {
		t.Errorf("rescan: skipped=%d unchanged=%d added=%d", stats2.ArchivesSkipped.Load(), stats2.BooksUnchanged.Load(), stats2.BooksAdded.Load())
	}
}

func TestScanFallbackZipDisabled(t *testing.T) {
	s, st, lib := newTestScanner(t)
	s.cfg.InpxEnable = false
	s.cfg.ZipScan = false
	copyFile(t, "../bookmeta/testdata/books.zip", filepath.Join(lib, "books.zip"))
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(allBooks(t, st)) != 0 || stats.IgnoredFiles.Load() != 1 {
		t.Errorf("books=%d ignored=%d", len(allBooks(t, st)), stats.IgnoredFiles.Load())
	}
}

func TestScanFallbackCp866Zip(t *testing.T) {
	s, st, lib := newTestScanner(t)
	s.cfg.InpxEnable = false
	s.cfg.ZipScan = true
	copyFile(t, "testdata/cp866.zip", filepath.Join(lib, "ru.zip"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	books := allBooks(t, st)
	if len(books) != 1 {
		t.Fatalf("books: %d", len(books))
	}
	if books[0].Filename != "Тест.fb2" {
		t.Errorf("filename: %q", books[0].Filename)
	}
	if books[0].Title != "The Sanctuary Sparrow" {
		t.Errorf("title: %q", books[0].Title)
	}
	if !lookupUIDOK(t, s, st, "ru.zip/Тест.fb2") {
		t.Error("uid identity missing")
	}
}

func TestScanFallbackMultiDirPairing(t *testing.T) {
	s, st, lib := newTestScanner(t)
	s.cfg.InpxEnable = false
	const dirs, per = 20, 100
	fixture := filepath.Join(lib, "fixture.fb2")
	copyFile(t, "../bookmeta/testdata/262001.fb2", fixture)
	expected := map[string]bool{}
	for d := 0; d < dirs; d++ {
		dir := filepath.Join(lib, fmt.Sprintf("dir%02d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < per; i++ {
			name := fmt.Sprintf("dir%02d_book_%04d.fb2", d, i)
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
			expected[fmt.Sprintf("dir%02d/%s", d, name)] = true
		}
	}
	if err := os.Remove(fixture); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.BooksAdded.Load() != int64(dirs*per) || stats.BooksUnchanged.Load() != 0 {
		t.Fatalf("stats: added=%d unchanged=%d", stats.BooksAdded.Load(), stats.BooksUnchanged.Load())
	}
	books := allBooks(t, st)
	if len(books) != dirs*per {
		t.Fatalf("books: %d", len(books))
	}
	for i := range books {
		b := &books[i]
		want := b.Catalog + "/" + b.Filename
		if !expected[want] {
			t.Fatalf("book %d: mispaired identity %q (path=%q filename=%q)", i, want, b.Path, b.Filename)
		}
		if b.Path != b.Catalog {
			t.Fatalf("book %d: path %q != catalog %q", i, b.Path, b.Catalog)
		}
		delete(expected, want)
	}
	if len(expected) != 0 {
		t.Fatalf("missing %d books, e.g. %q", len(expected), firstKey(expected))
	}
}

func firstKey(m map[string]bool) string {
	for k := range m {
		return k
	}
	return ""
}
