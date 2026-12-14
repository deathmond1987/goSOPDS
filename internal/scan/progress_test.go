package scan

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

const (
	progressFillFiles = 500
	progressFillFmt   = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
<description><title-info><book-title>Fill %04d</book-title><author><first-name>Fill</first-name><last-name>Test</last-name></author></title-info></description>
<body><body/></body>
</FictionBook>
`
)

func newCountScanner(t *testing.T, lib string, buf *bytes.Buffer) *Scanner {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := slog.NewTextHandler(os.Stderr, nil)
	if buf != nil {
		h = slog.NewTextHandler(buf, nil)
	}
	return New(st, config.Config{
		RootLib:        lib,
		BookExtensions: ".pdf .djvu .fb2 .epub",
		InpxEnable:     true,
		InpxSkip:       true,
		ZipScan:        true,
		ScanWorkers:    2,
		ScanLogEvery:   time.Millisecond,
	}, slog.New(h))
}

func TestCountCandidates(t *testing.T) {
	lib := t.TempDir()
	for _, name := range []string{"a.fb2", "b.epub", "c.mobi", "d.inpx", "e.zip", "f.txt"} {
		if err := os.WriteFile(filepath.Join(lib, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(lib, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"g.fb2", "h.zip"} {
		if err := os.WriteFile(filepath.Join(lib, "sub", name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := newCountScanner(t, lib, nil)
	if got := s.countCandidates(context.Background()); got != 3 {
		t.Fatalf("count = %d, want 3 (root inpx only + sub book + sub zip)", got)
	}
	s.cfg.InpxEnable = false
	if got := s.countCandidates(context.Background()); got != 5 {
		t.Fatalf("count inpx off = %d, want 5 (c.mobi and f.txt are not books)", got)
	}
	s.cfg.InpxEnable = true
	s.cfg.ZipScan = false
	if got := s.countCandidates(context.Background()); got != 2 {
		t.Fatalf("count zip off = %d, want 2 (root inpx + sub book)", got)
	}
}

func buildInpx(t *testing.T, path, inpContent string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("list.inp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(inpContent)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestScanInpxPriorityCounters(t *testing.T) {
	lib := t.TempDir()
	buildInpx(t, filepath.Join(lib, "cat.inpx"),
		"A1\x04g1\x04Title1\x04\x042\x04book1\x0412345\x04\x040\x04fb2\x042020-01-01\x04ru")
	if err := os.WriteFile(filepath.Join(lib, "e.zip"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newCountScanner(t, lib, nil)
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.FilesTotal.Load() != 1 {
		t.Fatalf("FilesTotal = %d, want 1 (inpx only, dir has inpx)", stats.FilesTotal.Load())
	}
	if stats.FilesDone.Load() != 1 {
		t.Fatalf("FilesDone = %d, want 1", stats.FilesDone.Load())
	}
	if stats.BadFiles.Load() != 0 {
		t.Fatalf("BadFiles = %d, want 0", stats.BadFiles.Load())
	}
	stats2, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2.FilesTotal.Load() != 1 || stats2.FilesDone.Load() != 1 {
		t.Fatalf("second scan: total=%d done=%d, want 1/1", stats2.FilesTotal.Load(), stats2.FilesDone.Load())
	}
	if got := stats2.InpxSkipped.Load() + stats2.InpxProcessed.Load(); got != 1 {
		t.Fatalf("second scan: skipped=%d processed=%d, want sum 1", stats2.InpxSkipped.Load(), stats2.InpxProcessed.Load())
	}
}

func TestScanProgressLog(t *testing.T) {
	lib := t.TempDir()
	copyFile(t, "../bookmeta/testdata/262001.fb2", filepath.Join(lib, "262001.fb2"))
	copyFile(t, "../bookmeta/testdata/badfile.fb2", filepath.Join(lib, "badfile.fb2"))
	if err := os.MkdirAll(filepath.Join(lib, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, "../bookmeta/testdata/robin_cook.mobi", filepath.Join(lib, "sub", "robin_cook.mobi"))
	for i := 0; i < progressFillFiles; i++ {
		body := []byte(fmt.Sprintf(progressFillFmt, i))
		if err := os.WriteFile(filepath.Join(lib, fmt.Sprintf("fill%04d.fb2", i)), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	s := newCountScanner(t, lib, &buf)
	stats, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := int64(2 + progressFillFiles)
	if stats.FilesTotal.Load() != want {
		t.Fatalf("FilesTotal = %d, want %d", stats.FilesTotal.Load(), want)
	}
	if stats.FilesDone.Load() != want {
		t.Fatalf("FilesDone = %d, want %d", stats.FilesDone.Load(), want)
	}
	out := buf.String()
	if !strings.Contains(out, "candidates found") {
		t.Fatal("no candidates log line")
	}
	if !strings.Contains(out, "scan progress") {
		t.Fatal("no progress lines")
	}
	if !strings.Contains(out, "remaining=") {
		t.Fatal("progress line without remaining")
	}
}
