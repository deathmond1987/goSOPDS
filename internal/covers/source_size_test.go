package covers

import (
	"os"
	"path/filepath"
	"testing"

	"gosopds/internal/store"
)

func TestSourceSizePlainFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "lib")
	if err := os.MkdirAll(filepath.Join(root, "Books"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Books", "plain.fb2"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := store.Book{UID: 1, Path: "Books", Filename: "plain.fb2", CatType: store.CatNormal}
	size, err := SourceSize(b, root)
	if err != nil || size != 10 {
		t.Fatalf("plain size = %d, err = %v", size, err)
	}

	missing := store.Book{UID: 2, Path: "Books", Filename: "gone.fb2", CatType: store.CatNormal}
	if _, err := SourceSize(missing, root); err == nil {
		t.Fatal("missing plain file must error")
	}
}

func TestSourceSizeZipEntry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "lib")
	writeZipWithEntry(t, filepath.Join(root, "Books", "list.zip"), "book.fb2", []byte("01234567"))

	b := store.Book{UID: 1, Path: "Books/list.zip", Filename: "book.fb2", CatType: store.CatZip}
	size, err := SourceSize(b, root)
	if err != nil || size != 8 {
		t.Fatalf("zip entry size = %d, err = %v", size, err)
	}

	missingEntry := store.Book{UID: 2, Path: "Books/list.zip", Filename: "nope.fb2", CatType: store.CatZip}
	if _, err := SourceSize(missingEntry, root); err == nil {
		t.Fatal("missing zip entry must error")
	}
	missingArchive := store.Book{UID: 3, Path: "Books/none.zip", Filename: "book.fb2", CatType: store.CatZip}
	if _, err := SourceSize(missingArchive, root); err == nil {
		t.Fatal("missing archive must error")
	}
}
