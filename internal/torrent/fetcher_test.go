package torrent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makePattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i%251 + 1)
	}
	return b
}

func buildTestTorrent(t *testing.T, dir string, files []TorrentFile, contents map[string][]byte) (string, []byte) {
	t.Helper()
	var concat []byte
	var list []any
	for _, f := range files {
		data := contents[f.Path]
		concat = append(concat, data...)
		list = append(list, map[string]any{
			"length": int64(f.Size),
			"path":   []any{filepath.Base(f.Path)},
		})
	}
	pl := int64(16384)
	blob := piecesBlob(concat, pl)
	tb := bencode(map[string]any{
		"announce": "",
		"info": map[string]any{
			"name":         "Pack",
			"piece length": pl,
			"pieces":       string(blob),
			"files":        list,
		},
	})
	tpath := filepath.Join(dir, "pack.torrent")
	if err := os.WriteFile(tpath, tb, 0o644); err != nil {
		t.Fatal(err)
	}
	return tpath, concat
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestAnacrolixFetchAllPresent(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	b := makePattern(10000)
	files := []TorrentFile{
		{Path: "Pack/a.fb2", Size: int64(len(a))},
		{Path: "Pack/b.fb2", Size: int64(len(b))},
	}
	contents := map[string][]byte{"Pack/a.fb2": a, "Pack/b.fb2": b}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "b.fb2"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(m.Changed) != 0 {
		t.Fatalf("changed = %v", m.Changed)
	}
	if m.TotalSize != int64(len(a)+len(b)) {
		t.Fatalf("total = %d", m.TotalSize)
	}
	if len(m.Files) != 2 || m.Files[0].Path != "Pack/a.fb2" || m.Files[1].Path != "Pack/b.fb2" {
		t.Fatalf("files = %+v", m.Files)
	}
	if m.PieceLength != 16384 || m.PieceCount != 4 {
		t.Fatalf("piece = %d/%d", m.PieceLength, m.PieceCount)
	}
	if len(m.InfoHash) != 40 {
		t.Fatalf("infohash = %q", m.InfoHash)
	}
}

func TestAnacrolixFetchDeltaWaitsForPeers(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	b := makePattern(10000)
	files := []TorrentFile{
		{Path: "Pack/a.fb2", Size: int64(len(a))},
		{Path: "Pack/b.fb2", Size: int64(len(b))},
	}
	contents := map[string][]byte{"Pack/a.fb2": a, "Pack/b.fb2": b}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	m, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v (meta changed=%v), want deadline exceeded", err, m)
	}
}
