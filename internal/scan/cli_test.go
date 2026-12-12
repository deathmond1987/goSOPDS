package scan

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gosopds/internal/store"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = orig
	out, readErr := io.ReadAll(r)
	r.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(out), runErr
}

func TestFileInZip(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "book.zip")
	f, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("inner.fb2")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("<FictionBook/>"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if !fileInZip(zp, "inner.fb2") {
		t.Error("existing entry must be found")
	}
	if fileInZip(zp, "absent.fb2") {
		t.Error("missing entry must not be found")
	}
	plain := filepath.Join(dir, "plain.fb2")
	if err := os.WriteFile(plain, []byte("<FictionBook/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fileInZip(plain, "inner.fb2") {
		t.Error("non-zip file must not match")
	}
	if fileInZip(filepath.Join(dir, "missing.zip"), "inner.fb2") {
		t.Error("missing archive must not match")
	}
	broken := filepath.Join(dir, "broken.zip")
	if err := os.WriteFile(broken, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fileInZip(broken, "inner.fb2") {
		t.Error("broken archive must not match")
	}
}

func TestPrintStats(t *testing.T) {
	out, err := captureStdout(t, func() error {
		printStats(&Stats{})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"***** sopds-scan", "Books added", "Bad archives", "Time estimated"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestScanRunCLI(t *testing.T) {
	lib := t.TempDir()
	data := t.TempDir()
	inpxPath := filepath.Join(lib, "Books", "lib.inpx")
	makeInpx(t, inpxPath, "", map[string]string{"list.inp": sampleInp()})
	if err := os.WriteFile(filepath.Join(lib, "ignore.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GOSOPDS_DATA_DIR", data)
	t.Setenv("GOSOPDS_ROOT_LIB", lib)
	t.Setenv("GOSOPDS_SCAN_WORKERS", "2")
	t.Setenv("GOSOPDS_INPX_ENABLE", "true")
	t.Setenv("GOSOPDS_ZIPSCAN", "true")

	out, err := captureStdout(t, func() error {
		return Run(context.Background(), nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "***** sopds-scan") {
		t.Errorf("scan stats not printed:\n%s", out)
	}
	if !strings.Contains(out, "Books added          : 2") {
		t.Errorf("expected 2 books added:\n%s", out)
	}

	st, err := store.Open(filepath.Join(data, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	books := allBooks(t, st)
	if len(books) != 2 {
		t.Fatalf("books in db = %d, want 2", len(books))
	}
}
