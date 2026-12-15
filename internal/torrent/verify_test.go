package torrent

import (
	"context"
	"crypto/sha1"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gosopds/internal/store"
)

func piecesBlob(data []byte, pieceLen int64) []byte {
	var out []byte
	h := sha1.New()
	for off := int64(0); off < int64(len(data)); off += pieceLen {
		end := off + pieceLen
		if end > int64(len(data)) {
			end = int64(len(data))
		}
		h.Reset()
		h.Write(data[off:end])
		out = append(out, h.Sum(nil)...)
	}
	return out
}

func writeLibFile(t *testing.T, root, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyLibraryAllPresent(t *testing.T) {
	tmp := t.TempDir()
	writeLibFile(t, tmp, "a.fb2", "aaaa")
	writeLibFile(t, tmp, "b.fb2", "bbbb")
	meta := &TorrentInfo{
		PieceLength: 4,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 4},
			{Path: "b.fb2", Size: 4},
		},
		TotalSize: 8,
	}
	blob := piecesBlob([]byte("aaaabbbb"), 4)
	vr, err := verifyLibrary(context.Background(), meta, blob, 4, tmp, nil, nil, nil)
	if err != nil {
		t.Fatalf("verifyLibrary: %v", err)
	}
	if len(vr.Changed) != 0 {
		t.Fatalf("changed = %v", vr.Changed)
	}
	if len(vr.Have) != 2 || !vr.Have[0] || !vr.Have[1] {
		t.Fatalf("have = %v", vr.Have)
	}
	if vr.MissingBytes != 0 {
		t.Fatalf("missing = %d", vr.MissingBytes)
	}
}

func TestVerifyLibraryDetectsChanged(t *testing.T) {
	tmp := t.TempDir()
	writeLibFile(t, tmp, "a.fb2", "aaaa")
	writeLibFile(t, tmp, "b.fb2", "XXXX")
	meta := &TorrentInfo{
		PieceLength: 4,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 4},
			{Path: "b.fb2", Size: 4},
		},
		TotalSize: 8,
	}
	blob := piecesBlob([]byte("aaaabbbb"), 4)
	vr, err := verifyLibrary(context.Background(), meta, blob, 4, tmp, nil, nil, nil)
	if err != nil {
		t.Fatalf("verifyLibrary: %v", err)
	}
	if len(vr.Changed) != 1 || vr.Changed[0] != "b.fb2" {
		t.Fatalf("changed = %v", vr.Changed)
	}
	if !vr.Have[0] || vr.Have[1] {
		t.Fatalf("have = %v", vr.Have)
	}
	if vr.MissingBytes != 4 {
		t.Fatalf("missing = %d", vr.MissingBytes)
	}
}

func TestVerifyLibraryMissingFile(t *testing.T) {
	tmp := t.TempDir()
	writeLibFile(t, tmp, "b.fb2", "bbbb")
	meta := &TorrentInfo{
		PieceLength: 4,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 4},
			{Path: "b.fb2", Size: 4},
		},
		TotalSize: 8,
	}
	blob := piecesBlob([]byte("aaaabbbb"), 4)
	vr, err := verifyLibrary(context.Background(), meta, blob, 4, tmp, nil, nil, nil)
	if err != nil {
		t.Fatalf("verifyLibrary: %v", err)
	}
	if len(vr.Changed) != 1 || vr.Changed[0] != "a.fb2" {
		t.Fatalf("changed = %v", vr.Changed)
	}
	if vr.Have[0] || !vr.Have[1] {
		t.Fatalf("have = %v", vr.Have)
	}
}

func TestVerifyLibraryMissingBytesCountedOnce(t *testing.T) {
	const pieceLen = 4
	meta := &TorrentInfo{
		PieceLength: pieceLen,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 6},
			{Path: "b.fb2", Size: 6},
		},
		TotalSize: 12,
	}
	blob := piecesBlob([]byte("123456789012"), pieceLen)

	t.Run("all files missing", func(t *testing.T) {
		vr, err := verifyLibrary(context.Background(), meta, blob, pieceLen, t.TempDir(), nil, nil, nil)
		if err != nil {
			t.Fatalf("verifyLibrary: %v", err)
		}
		if vr.MissingBytes != 12 {
			t.Fatalf("missing = %d", vr.MissingBytes)
		}
	})

	t.Run("shared boundary piece", func(t *testing.T) {
		tmp := t.TempDir()
		writeLibFile(t, tmp, "a.fb2", "123456")
		vr, err := verifyLibrary(context.Background(), meta, blob, pieceLen, tmp, nil, nil, nil)
		if err != nil {
			t.Fatalf("verifyLibrary: %v", err)
		}
		if vr.MissingBytes != 8 {
			t.Fatalf("missing = %d", vr.MissingBytes)
		}
	})
}

func TestVerifyLibraryCrossPieceFile(t *testing.T) {
	tmp := t.TempDir()
	writeLibFile(t, tmp, "a.fb2", "123456")
	writeLibFile(t, tmp, "b.fb2", "789012")
	meta := &TorrentInfo{
		PieceLength: 8,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 6},
			{Path: "b.fb2", Size: 6},
		},
		TotalSize: 12,
	}
	blob := piecesBlob([]byte("123456789012"), 8)
	vr, err := verifyLibrary(context.Background(), meta, blob, 8, tmp, nil, nil, nil)
	if err != nil {
		t.Fatalf("verifyLibrary: %v", err)
	}
	if len(vr.Changed) != 0 {
		t.Fatalf("changed = %v", vr.Changed)
	}
	if len(vr.Have) != 2 || !vr.Have[0] || !vr.Have[1] {
		t.Fatalf("have = %v", vr.Have)
	}
}

func TestVerifyStampCache(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "cache.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cache := &PieceCache{st: st}
	writeLibFile(t, tmp, "a.fb2", "aaaa")
	writeLibFile(t, tmp, "b.fb2", "bbbb")
	meta := &TorrentInfo{
		PieceLength: 4,
		Files: []TorrentFile{
			{Path: "a.fb2", Size: 4},
			{Path: "b.fb2", Size: 4},
		},
		TotalSize: 8,
	}
	blob := piecesBlob([]byte("aaaabbbb"), 4)
	ctx := context.Background()

	vr1, err := verifyLibrary(ctx, meta, blob, 4, tmp, cache, nil, nil)
	if err != nil {
		t.Fatalf("verify 1: %v", err)
	}
	if len(vr1.Changed) != 0 {
		t.Fatalf("verify 1 changed = %v", vr1.Changed)
	}
	if s, ok := cache.Get("a.fb2"); !ok || !s.Ok || s.Size != 4 {
		t.Fatalf("stamp not cached: %+v ok=%v", s, ok)
	}

	now := time.Now()
	if err := os.Chtimes(filepath.Join(tmp, "b.fb2"), now, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	vr2, err := verifyLibrary(ctx, meta, blob, 4, tmp, cache, nil, nil)
	if err != nil {
		t.Fatalf("verify 2: %v", err)
	}
	if len(vr2.Changed) != 0 {
		t.Fatalf("verify 2 changed = %v", vr2.Changed)
	}

	writeLibFile(t, tmp, "b.fb2", "cccc")
	if err := os.Chtimes(filepath.Join(tmp, "b.fb2"), now, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	vr3, err := verifyLibrary(ctx, meta, blob, 4, tmp, cache, nil, nil)
	if err != nil {
		t.Fatalf("verify 3: %v", err)
	}
	if len(vr3.Changed) != 1 || vr3.Changed[0] != "b.fb2" {
		t.Fatalf("verify 3 changed = %v", vr3.Changed)
	}

	writeLibFile(t, tmp, "b.fb2", "bbbb")
	if err := os.Chtimes(filepath.Join(tmp, "b.fb2"), now, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	vr4, err := verifyLibrary(ctx, meta, blob, 4, tmp, cache, nil, nil)
	if err != nil {
		t.Fatalf("verify 4: %v", err)
	}
	if len(vr4.Changed) != 0 {
		t.Fatalf("verify 4 changed = %v", vr4.Changed)
	}
	if s, ok := cache.Get("b.fb2"); !ok || !s.Ok || s.Mtime != now.Add(6*time.Second).UnixNano() {
		t.Fatalf("stamp not refreshed: %+v ok=%v", s, ok)
	}
}

func TestPieceCacheRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "cache.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := &PieceCache{st: st}
	if _, ok := c.Get("missing.fb2"); ok {
		t.Fatal("unexpected hit for missing key")
	}
	ts := time.Now().UnixNano()
	c.Put("x.fb2", fileStamp{Size: 5, Mtime: ts, Ok: true})
	c.Put("y.fb2", fileStamp{Size: 7, Mtime: ts, Ok: false})
	s, ok := c.Get("x.fb2")
	if !ok || s.Size != 5 || s.Mtime != ts || !s.Ok {
		t.Fatalf("x.fb2 = %+v ok=%v", s, ok)
	}
	s, ok = c.Get("y.fb2")
	if !ok || s.Ok {
		t.Fatalf("y.fb2 = %+v ok=%v", s, ok)
	}
}
