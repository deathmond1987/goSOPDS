package search

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gosopds/internal/store"
)

func seedDataDir(t *testing.T, titles []string) string {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	seedBooks(t, st, titles)
	st.Close()
	t.Setenv("GOSOPDS_DATA_DIR", dataDir)
	return dataDir
}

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

func TestSearchRunUsage(t *testing.T) {
	if err := Run(context.Background(), nil); err != nil {
		t.Fatalf("no args: %v", err)
	}
	if err := Run(context.Background(), []string{"bogus"}); err != nil {
		t.Fatalf("unknown cmd: %v", err)
	}
}

func TestSearchReindexCLI(t *testing.T) {
	seedDataDir(t, parityTitles[:12])
	out, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"reindex"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "reindex: books=") {
		t.Errorf("unexpected output: %q", out)
	}
	if _, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"reindex"})
	}); err != nil {
		t.Fatalf("second reindex: %v", err)
	}
}

func TestSearchQueryCLI(t *testing.T) {
	seedDataDir(t, parityTitles)
	if err := Run(context.Background(), []string{"query"}); err == nil {
		t.Error("query without args must fail")
	}
	if err := Run(context.Background(), []string{"query", "x", "term"}); err == nil {
		t.Error("unknown searchtype must fail")
	}
	for _, code := range []string{"m", "b", "e", "a", "s", "g"} {
		out, err := captureStdout(t, func() error {
			return Run(context.Background(), []string{"query", code, "тест"})
		})
		if err != nil {
			t.Fatalf("query %s: %v", code, err)
		}
		if !strings.Contains(out, "total: ") {
			t.Errorf("query %s output missing total: %q", code, out)
		}
	}
}

func TestSearchQueryCLIFindsBook(t *testing.T) {
	seedDataDir(t, parityTitles)
	out, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"query", "m", parityTitles[0]})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "total: 1") && !strings.Contains(out, "\t"+parityTitles[0]+"\n") {
		t.Errorf("expected hit for %q:\n%s", parityTitles[0], out)
	}
}

func TestSearchFacetsCLI(t *testing.T) {
	seedDataDir(t, parityTitles)
	if _, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"facets"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"facets", "1033", "а"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), []string{"facets", "abc"}); err == nil {
		t.Error("bad lang code must fail")
	}
}

func TestSearchFacetsCLIReportsBooks(t *testing.T) {
	seedDataDir(t, []string{"Марс", "Мастер и Маргарита", "Мария"})
	out, err := captureStdout(t, func() error {
		return Run(context.Background(), []string{"facets", "1", "МА"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "groups: 2 books: 3") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestSearchQueryCLILockedDatabase(t *testing.T) {
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t.Setenv("GOSOPDS_DATA_DIR", dataDir)
	start := time.Now()
	_, err = captureStdout(t, func() error {
		return Run(context.Background(), []string{"query", "m", "тест"})
	})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "locked by another process") {
		t.Fatalf("err = %v, want lock message", err)
	}
	if elapsed > 10*time.Second {
		t.Errorf("locked query took %s, want fail-fast", elapsed.Round(100*time.Millisecond))
	}
}
