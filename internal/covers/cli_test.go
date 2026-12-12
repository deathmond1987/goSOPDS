package covers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func cliStore(t *testing.T, dataDir string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func seedCLIBooks(t *testing.T, dataDir string, books ...store.Book) {
	t.Helper()
	st := cliStore(t, dataDir)
	defer st.Close()
	err := st.Update(func(tx *bolt.Tx) error {
		for _, b := range books {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func markKeys(t *testing.T, dataDir string) []string {
	t.Helper()
	st := cliStore(t, dataDir)
	defer st.Close()
	var keys []string
	err := st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, _ []byte) error {
			keys = append(keys, string(k))
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func markCount(t *testing.T, dataDir string) int {
	t.Helper()
	st := cliStore(t, dataDir)
	defer st.Close()
	n := 0
	err := st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, _ []byte) error {
			n++
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func countCacheFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d != nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestCoversRunUsage(t *testing.T) {
	if err := Run(context.Background(), nil); err != nil {
		t.Fatalf("no args: %v", err)
	}
	if err := Run(context.Background(), []string{"bogus"}); err != nil {
		t.Fatalf("unknown cmd: %v", err)
	}
}

func TestCoversPrewarm(t *testing.T) {
	dataDir := t.TempDir()
	rootLib := t.TempDir()
	dir := filepath.Join(rootLib, "author")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	coverFB2 := makeFB2("cover", b64(makeJPEG(t, 40, 60)), "")
	plainFB2 := makeFB2("", "", b64(makeJPEG(t, 20, 20)))
	if err := os.WriteFile(filepath.Join(dir, "withcover.fb2"), coverFB2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nocover.fb2"), plainFB2, 0o644); err != nil {
		t.Fatal(err)
	}
	seedCLIBooks(t, dataDir,
		store.Book{UID: 1, Filename: "withcover.fb2", Path: "author", Ext: "fb2", Avail: 1, Title: "Covered"},
		store.Book{UID: 2, Filename: "nocover.fb2", Path: "author", Ext: "fb2", Avail: 1, Title: "Plain"},
		store.Book{UID: 3, Filename: "missing.fb2", Path: "author", Ext: "fb2", Avail: 0, Title: "Gone"},
	)

	t.Setenv("GOSOPDS_DATA_DIR", dataDir)
	t.Setenv("GOSOPDS_ROOT_LIB", rootLib)
	t.Setenv("GOSOPDS_COVER_EXTRACT_CONCURRENCY", "2")

	if err := Run(context.Background(), []string{"prewarm"}); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dataDir, "cache", "covers")
	if countCacheFiles(t, cacheDir) == 0 {
		t.Fatal("prewarm produced no cache files")
	}
	keys := markKeys(t, dataDir)
	for _, want := range []string{"latest/1", "latest/2"} {
		if !contains(keys, want) {
			t.Errorf("marks %v missing %q", keys, want)
		}
	}
	if contains(keys, "latest/3") {
		t.Errorf("unavailable book must be skipped: %v", keys)
	}
	stamps := 0
	for _, k := range keys {
		if !strings.HasPrefix(k, "latest/") {
			stamps++
		}
	}
	if stamps != 2 {
		t.Errorf("stamp marks = %d, want 2 (%v)", stamps, keys)
	}
	files := countCacheFiles(t, cacheDir)
	if err := Run(context.Background(), []string{"prewarm"}); err != nil {
		t.Fatal(err)
	}
	if again := countCacheFiles(t, cacheDir); again != files {
		t.Errorf("second prewarm changed cache: %d -> %d", files, again)
	}
}

func TestCoversPrewarmCancelled(t *testing.T) {
	dataDir := t.TempDir()
	rootLib := t.TempDir()
	dir := filepath.Join(rootLib, "author")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fb2 := makeFB2("cover", b64(makeJPEG(t, 40, 60)), "")
	var books []store.Book
	for i := 0; i < 8; i++ {
		name := string(rune('a'+i)) + ".fb2"
		if err := os.WriteFile(filepath.Join(dir, name), fb2, 0o644); err != nil {
			t.Fatal(err)
		}
		books = append(books, store.Book{UID: uint64(i + 1), Filename: name, Path: "author", Ext: "fb2", Avail: 1})
	}
	seedCLIBooks(t, dataDir, books...)
	t.Setenv("GOSOPDS_DATA_DIR", dataDir)
	t.Setenv("GOSOPDS_ROOT_LIB", rootLib)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := prewarm(ctx); err == nil {
		t.Error("cancelled context must abort prewarm")
	}
}

func TestCoversCleanup(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := filepath.Join(dataDir, "cache", "covers", "01")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "1-x.jpg"), []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "1-x.orig"), []byte("orig"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := cliStore(t, dataDir)
	err := st.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("covers"))
		if err != nil {
			return err
		}
		return b.Put([]byte("1/x"), []byte(`{"state":"ok"}`))
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	t.Setenv("GOSOPDS_DATA_DIR", dataDir)
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if n := countCacheFiles(t, filepath.Join(dataDir, "cache", "covers")); n != 0 {
		t.Errorf("cleanup left %d files", n)
	}
	if marks := markCount(t, dataDir); marks != 0 {
		t.Errorf("cleanup left %d marks", marks)
	}
}
