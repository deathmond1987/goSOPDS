package torrent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newPieceStore(t *testing.T, piecesDir string, pieceLen, total int64) *libStorage {
	t.Helper()
	if err := os.MkdirAll(piecesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &libStorage{
		piecesDir: piecesDir,
		root:      filepath.Join(filepath.Dir(piecesDir), "lib"),
		log:       discardLogger(),
		inStore:   map[int]bool{},
		fresh:     map[int]bool{},
		handles:   map[int]*os.File{},
		pieceLen:  pieceLen,
		total:     total,
	}
}

func TestWalkStoreDropsShortPiece(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen*5000)

	full := make([]byte, pieceLen)
	short := full[:100]
	for _, idx := range []int{4211, 7} {
		if err := os.MkdirAll(filepath.Dir(storeFilePath(piecesDir, idx)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(storeFilePath(piecesDir, 4211), short, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storeFilePath(piecesDir, 7), full, 0o644); err != nil {
		t.Fatal(err)
	}
	s.walkStore(piecesDir)

	if s.inStore[4211] {
		t.Fatal("short piece must not be trusted")
	}
	if !s.inStore[7] {
		t.Fatal("complete piece must be trusted")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 4211)); !os.IsNotExist(err) {
		t.Fatalf("short piece must be moved aside, err = %v", err)
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 4211) + ".bad"); err != nil {
		t.Fatalf("quarantined piece missing: %v", err)
	}
}

func TestMarkCompleteRequiresFullPiece(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	path := storeFilePath(piecesDir, 3)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen*10)
	s.handles[3] = f
	t.Cleanup(func() { _ = s.closeAll() })
	p := &libPiece{st: s, idx: 3}

	if err := p.MarkComplete(); err == nil {
		t.Fatal("MarkComplete must refuse a short piece")
	}
	if s.inStore[3] {
		t.Fatal("short piece must not be marked in store")
	}
	if c := p.Completion(); c.Complete {
		t.Fatal("completion must be false for a short piece")
	}

	if _, err := f.WriteAt(make([]byte, pieceLen-3), 3); err != nil {
		t.Fatal(err)
	}
	if err := p.MarkComplete(); err != nil {
		t.Fatalf("MarkComplete on a full piece: %v", err)
	}
	if !s.inStore[3] {
		t.Fatal("full piece must be marked in store")
	}
	if c := p.Completion(); !c.Complete {
		t.Fatal("completion must be true for a full piece")
	}
}

func TestReadAtDoesNotTrustShortPiece(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	if err := os.MkdirAll(filepath.Dir(storeFilePath(piecesDir, 0)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storeFilePath(piecesDir, 0), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen*10)
	t.Cleanup(func() { _ = s.closeAll() })
	p := &libPiece{st: s, idx: 0}

	_, err := p.ReadAt(make([]byte, pieceLen), 0)
	if err != io.ErrUnexpectedEOF {
		t.Fatalf("short piece with no library coverage: err = %v", err)
	}
	if s.inStore[0] {
		t.Fatal("reading a short piece must not mark it complete")
	}
}

func TestReadLibraryUncoveredRangeErrors(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLibFile(t, root, "a.fb2", strings.Repeat("x", 256))
	s := newPieceStore(t, filepath.Join(tmp, "pieces"), 256, 512)
	s.root = root
	s.layouts = []fileLayout{{Rel: "a.fb2", TPath: "Pack/a.fb2", Off: 0, Length: 256}}
	p := &libPiece{st: s, idx: 1}

	buf := make([]byte, 256)
	n, err := p.readLibrary(buf, 256)
	if err != io.ErrUnexpectedEOF || n != 0 {
		t.Fatalf("uncovered range must fail, got n=%d err=%v", n, err)
	}

	p0 := &libPiece{st: s, idx: 0}
	buf0 := make([]byte, 256)
	n, err = p0.readLibrary(buf0, 0)
	if err != nil || n != 256 || string(buf0) != strings.Repeat("x", 256) {
		t.Fatalf("covered range must read through, got n=%d err=%v", n, err)
	}
}

func TestVerifyPlacedDetectsCorruption(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "lib")
	data := []byte("0123456789")
	writeLibFile(t, root, "a.fb2", string(data))
	meta := &TorrentInfo{
		Name:        "Pack",
		PieceLength: 10,
		TotalSize:   10,
		Files:       []TorrentFile{{Path: "Pack/a.fb2", Size: 10}},
		Changed:     []string{"a.fb2"},
		PieceHashes: piecesBlob(data, 10),
	}
	if err := verifyPlaced(context.Background(), meta, root, discardLogger()); err != nil {
		t.Fatalf("verifyPlaced on good data: %v", err)
	}

	writeLibFile(t, root, "a.fb2", "012345678X")
	if err := verifyPlaced(context.Background(), meta, root, discardLogger()); err == nil {
		t.Fatal("verifyPlaced must detect corrupted data")
	}

	meta.PieceHashes = nil
	if err := verifyPlaced(context.Background(), meta, root, discardLogger()); err != nil {
		t.Fatalf("verifyPlaced without piece hashes must skip, got %v", err)
	}
}

func TestEngineSyncReportsErrorOnCorruptPlacement(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("c", 40)
	data := []byte("0123456789")
	stub.metas[hash] = &TorrentInfo{
		InfoHash:    hash,
		Name:        "Pack",
		PieceLength: 10,
		TotalSize:   10,
		Files:       []TorrentFile{{Path: "Pack/book.fb2", Size: 10}},
		Changed:     []string{"book.fb2"},
		PieceHashes: piecesBlob(data, 10),
	}
	stub.pieces[hash] = map[int][]byte{0: []byte("XXXXXXXXXX")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	var scans []string
	eng.SetScanCallback(func(source string) { scans = append(scans, source) })

	err := eng.SyncNow(context.Background())
	if err == nil {
		t.Fatal("SyncNow must fail when the placed data does not match the torrent")
	}
	state := eng.loadState()
	if state.Status != StatusError {
		t.Fatalf("state = %+v, want %s", state, StatusError)
	}
	if len(scans) != 0 {
		t.Fatalf("scan must not run on a failed sync: %v", scans)
	}
	tracked, _ := eng.loadTracked()
	if len(tracked) != 0 {
		t.Fatalf("tracked must stay empty on a failed sync: %+v", tracked)
	}
	piecesDir := filepath.Join(eng.StagingDir(loadTorrentSettings(st)), hash, "pieces")
	if _, err := os.Stat(piecesDir); err != nil {
		t.Fatalf("staging must survive for a retry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "book.fb2")); err != nil {
		t.Fatalf("placed file missing: %v", err)
	}
}
