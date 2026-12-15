package torrent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type stubFetcher struct {
	calls  int
	err    error
	metas  map[string]*TorrentInfo
	pieces map[string]map[int][]byte
}

func (f *stubFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	m, err := ParseMagnet(req.Magnet)
	if err != nil {
		return nil, err
	}
	meta, ok := f.metas[m.InfoHash]
	if !ok {
		return nil, context.DeadlineExceeded
	}
	for idx, data := range f.pieces[m.InfoHash] {
		dst := storeFilePath(filepath.Join(req.StagingDir, meta.InfoHash, "pieces"), idx)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return nil, err
		}
	}
	return meta, nil
}

func setSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
	err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatalf("set setting %s: %v", key, err)
	}
}

func newTestEngine(t *testing.T) (*Engine, *store.Store, string, string, *stubFetcher) {
	t.Helper()
	tmp := t.TempDir()
	rootLib := filepath.Join(tmp, "lib")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(rootLib, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "test.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Config{RootLib: rootLib, DataDir: dataDir}
	eng := NewEngine(st, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	stub := &stubFetcher{metas: map[string]*TorrentInfo{}, pieces: map[string]map[int][]byte{}}
	eng.SetFetcher(stub)
	return eng, st, rootLib, dataDir, stub
}

func magnetFor(hash string) string {
	return "magnet:?xt=urn:btih:" + hash + "&dn=Pack"
}

func TestEngineSyncPlacesAndTracks(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("a", 40)
	stub.metas[hash] = &TorrentInfo{
		InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5,
		Changed:   []string{"book.fb2"},
	}
	stub.pieces[hash] = map[int][]byte{0: []byte("hello")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	var scans []string
	eng.SetScanCallback(func(source string) { scans = append(scans, source) })

	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(rootLib, "book.fb2"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("placed file: %q err=%v", data, err)
	}
	state := eng.loadState()
	if state.Status != StatusDone || state.InfoHash != hash {
		t.Fatalf("state = %+v", state)
	}
	tracked, _ := eng.loadTracked()
	if len(tracked) != 1 || tracked[0].Path != "book.fb2" || tracked[0].Size != 5 {
		t.Fatalf("tracked = %+v", tracked)
	}
	if len(scans) != 1 || scans[0] != "torrent_sync" {
		t.Fatalf("scan callbacks = %v", scans)
	}
	piecesDir := filepath.Join(eng.StagingDir(loadTorrentSettings(st)), hash, "pieces")
	if _, err := os.Stat(piecesDir); !os.IsNotExist(err) {
		t.Fatalf("pieces dir should be cleaned up, err = %v", err)
	}
}

func TestEngineSyncSkipsPlaceChangedWhenPlaced(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("c", 40)
	stub.metas[hash] = &TorrentInfo{
		InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5,
		Changed:   []string{"ghost.fb2"},
		Placed:    true,
	}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if state := eng.loadState(); state.Status != StatusDone {
		t.Fatalf("state = %+v", state)
	}
}

func TestStagingDirDefaultAndOverride(t *testing.T) {
	eng, st, rootLib, _, _ := newTestEngine(t)
	want := filepath.Join(rootLib, config.IncompleteDirName)
	if got := eng.StagingDir(loadTorrentSettings(st)); got != want {
		t.Fatalf("StagingDir = %q, want %q", got, want)
	}
	custom := filepath.Join(rootLib, "custom-staging")
	setSetting(t, st, "GOSOPDS_TORRENT_DIR", custom)
	if got := eng.StagingDir(loadTorrentSettings(st)); got != custom {
		t.Fatalf("override: StagingDir = %q, want %q", got, custom)
	}
}

func TestEngineStripsTopDir(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("7", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Lib", PieceLength: 1,
		Files:     []TorrentFile{{Path: "Lib/a.fb2", Size: 1}, {Path: "Lib/sub/b.fb2", Size: 1}},
		TotalSize: 2,
		Changed:   []string{"a.fb2", "sub/b.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("a"), 1: []byte("b")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "a.fb2")); err != nil {
		t.Fatalf("a.fb2 missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "sub", "b.fb2")); err != nil {
		t.Fatalf("sub/b.fb2 missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "Lib")); !os.IsNotExist(err) {
		t.Fatalf("top dir should not be created, err = %v", err)
	}
	tracked, _ := eng.loadTracked()
	seen := map[string]bool{}
	for _, f := range tracked {
		seen[f.Path] = true
	}
	if len(tracked) != 2 || !seen["a.fb2"] || !seen["sub/b.fb2"] {
		t.Fatalf("tracked = %v", tracked)
	}
}

func TestEngineNoStripWhenMixed(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("8", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Mix", PieceLength: 1,
		Files:     []TorrentFile{{Path: "a.fb2", Size: 1}, {Path: "Lib/b.fb2", Size: 1}},
		TotalSize: 2,
		Changed:   []string{"a.fb2", "Lib/b.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("a"), 1: []byte("b")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "a.fb2")); err != nil {
		t.Fatalf("a.fb2 missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "Lib", "b.fb2")); err != nil {
		t.Fatalf("Lib/b.fb2 missing: %v", err)
	}
}

func TestEngineTickSkipsUnchangedHash(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("b", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "book.fb2", Size: 1}}, TotalSize: 1, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("x")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	eng.tick(ctx)
	eng.tick(ctx)
	if stub.calls != 1 {
		t.Fatalf("fetch calls = %d, want 1", stub.calls)
	}
}

func TestEngineTickResyncsWhenPlacedFilesVanish(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("e", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("hello")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if err := os.Remove(filepath.Join(rootLib, "book.fb2")); err != nil {
		t.Fatal(err)
	}
	eng.tick(ctx)
	if stub.calls != 2 {
		t.Fatalf("tick must re-sync once library files vanish, fetch calls = %d", stub.calls)
	}
	data, err := os.ReadFile(filepath.Join(rootLib, "book.fb2"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("file should be restored: %q err=%v", data, err)
	}
}

func TestEngineTickResyncsWhenPlacedFileTruncated(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("f", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("hello")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootLib, "book.fb2"), []byte("hel"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.tick(ctx)
	if stub.calls != 2 {
		t.Fatalf("tick must re-sync a truncated file, fetch calls = %d", stub.calls)
	}
	data, err := os.ReadFile(filepath.Join(rootLib, "book.fb2"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("file should be restored: %q err=%v", data, err)
	}
}

func TestEngineTickVerifiesOnceWhenTrackedListHasNoSizes(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("1", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("hello")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	legacy, _ := json.Marshal([]string{"book.fb2"})
	if err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(bucketName)).Put([]byte("files"), legacy)
	}); err != nil {
		t.Fatal(err)
	}
	eng.tick(ctx)
	if stub.calls != 2 {
		t.Fatalf("legacy tracked list must force one verify, fetch calls = %d", stub.calls)
	}
	eng.tick(ctx)
	if stub.calls != 2 {
		t.Fatalf("verify must settle once sizes are known, fetch calls = %d", stub.calls)
	}
}

func TestEngineTickStaysStoppedWhenFilesVanish(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	hash := strings.Repeat("7", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 5, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("hello")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if err := os.Remove(filepath.Join(rootLib, "book.fb2")); err != nil {
		t.Fatal(err)
	}
	eng.saveState(stateDoc{Status: StatusStopped, InfoHash: hash, Name: "Pack"})
	eng.tick(ctx)
	if stub.calls != 1 {
		t.Fatalf("a stopped sync must stay stopped, fetch calls = %d", stub.calls)
	}
}

func TestEngineTickResumesAfterStopped(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("9", 40)
	stub.metas[hash] = &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "book.fb2", Size: 1}}, TotalSize: 1, Changed: []string{"book.fb2"}}
	stub.pieces[hash] = map[int][]byte{0: []byte("x")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	ctx := context.Background()
	if err := eng.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	eng.saveState(stateDoc{Status: StatusStopped, InfoHash: hash, Name: "Pack"})
	eng.tick(ctx)
	if stub.calls != 1 {
		t.Fatalf("tick must not resume stopped sync, calls = %d", stub.calls)
	}
}

func TestEnginePruneRemovesMissingFiles(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	h1 := strings.Repeat("c", 40)
	h2 := strings.Repeat("d", 40)
	stub.metas[h1] = &TorrentInfo{InfoHash: h1, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "a.fb2", Size: 1}, {Path: "b.fb2", Size: 1}}, TotalSize: 2,
		Changed: []string{"a.fb2", "b.fb2"}}
	stub.pieces[h1] = map[int][]byte{0: []byte("a"), 1: []byte("b")}
	stub.metas[h2] = &TorrentInfo{InfoHash: h2, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "a.fb2", Size: 1}}, TotalSize: 1, Changed: []string{"a.fb2"}}
	stub.pieces[h2] = map[int][]byte{0: []byte("a")}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(h1))
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(h2))
	eng.tick(context.Background())
	if _, err := os.Stat(filepath.Join(rootLib, "a.fb2")); err != nil {
		t.Fatalf("a.fb2 missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootLib, "b.fb2")); !os.IsNotExist(err) {
		t.Fatalf("b.fb2 should be pruned, stat err = %v", err)
	}
	tracked, _ := eng.loadTracked()
	if len(tracked) != 1 || tracked[0].Path != "a.fb2" {
		t.Fatalf("tracked = %+v", tracked)
	}
}

func TestEnginePruneDisabledKeepsFiles(t *testing.T) {
	eng, st, rootLib, _, stub := newTestEngine(t)
	h1 := strings.Repeat("e", 40)
	h2 := strings.Repeat("f", 40)
	stub.metas[h1] = &TorrentInfo{InfoHash: h1, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "a.fb2", Size: 1}, {Path: "b.fb2", Size: 1}}, TotalSize: 2,
		Changed: []string{"a.fb2", "b.fb2"}}
	stub.pieces[h1] = map[int][]byte{0: []byte("a"), 1: []byte("b")}
	stub.metas[h2] = &TorrentInfo{InfoHash: h2, Name: "Pack", PieceLength: 1,
		Files: []TorrentFile{{Path: "a.fb2", Size: 1}}, TotalSize: 1, Changed: []string{"a.fb2"}}
	stub.pieces[h2] = map[int][]byte{0: []byte("a")}
	setSetting(t, st, "GOSOPDS_TORRENT_PRUNE", "false")
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(h1))
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(h2))
	eng.tick(context.Background())
	if _, err := os.Stat(filepath.Join(rootLib, "b.fb2")); err != nil {
		t.Fatalf("b.fb2 should remain with prune=false: %v", err)
	}
}

func TestEngineFetchErrorSetsStatusError(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("0", 40)
	stub.err = context.DeadlineExceeded
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	err := eng.SyncNow(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	state := eng.loadState()
	if state.Status != StatusError || state.Error == "" {
		t.Fatalf("state = %+v", state)
	}
}

type progressThenFailFetcher struct{}

func (progressThenFailFetcher) Fetch(_ context.Context, req FetchRequest) (*TorrentInfo, error) {
	req.Progress(1234, 5678, 7)
	return nil, errors.New("boom")
}

type silentFailFetcher struct{}

func (silentFailFetcher) Fetch(_ context.Context, _ FetchRequest) (*TorrentInfo, error) {
	return nil, errors.New("boom")
}

func TestEngineFetchErrorKeepsProgress(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("9", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	eng.SetFetcher(progressThenFailFetcher{})
	if err := eng.SyncNow(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	state := eng.loadState()
	if state.Status != StatusError {
		t.Fatalf("status = %q, want %q", state.Status, StatusError)
	}
	if state.Downloaded != 1234 || state.Total != 5678 || state.Peers != 7 {
		t.Fatalf("progress lost on error: %+v", state)
	}
}

func TestEngineFetchErrorDoesNotBorrowOtherTorrentProgress(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	oldHash := strings.Repeat("1", 40)
	newHash := strings.Repeat("2", 40)
	eng.saveState(stateDoc{Status: StatusFetching, InfoHash: oldHash, Name: "Old",
		Downloaded: 999, Total: 1000, Peers: 3})
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(newHash))
	eng.SetFetcher(silentFailFetcher{})
	if err := eng.SyncNow(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	state := eng.loadState()
	if state.Downloaded != 0 || state.Total != 0 || state.Peers != 0 {
		t.Fatalf("borrowed progress from another torrent: %+v", state)
	}
}

func TestEngineFetchCanceledSetsStopped(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("5", 40)
	stub.err = context.Canceled
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	err := eng.SyncNow(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	state := eng.loadState()
	if state.Status != StatusStopped {
		t.Fatalf("state = %+v", state)
	}
}

func TestEngineSyncNowNoMagnet(t *testing.T) {
	eng, _, _, _, _ := newTestEngine(t)
	if err := eng.SyncNow(context.Background()); err == nil {
		t.Fatal("expected error without magnet")
	}
}

func TestPlaceChangedMixedSources(t *testing.T) {
	tmp := t.TempDir()
	staging := filepath.Join(tmp, "staging")
	root := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.fb2"), []byte("789012"), 0o644); err != nil {
		t.Fatal(err)
	}
	ih := strings.Repeat("3", 40)
	piecesDir := filepath.Join(staging, ih, "pieces")
	if err := os.MkdirAll(filepath.Dir(storeFilePath(piecesDir, 0)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storeFilePath(piecesDir, 0), []byte("12345678"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := &TorrentInfo{
		InfoHash: ih, Name: "Pack", PieceLength: 8,
		Files: []TorrentFile{
			{Path: "Pack/a.fb2", Size: 6},
			{Path: "Pack/b.fb2", Size: 6},
		},
		TotalSize: 12,
		Changed:   []string{"a.fb2", "b.fb2"},
	}
	if err := placeChanged(staging, meta, root, discardLogger()); err != nil {
		t.Fatalf("placeChanged: %v", err)
	}
	a, err := os.ReadFile(filepath.Join(root, "a.fb2"))
	if err != nil || string(a) != "123456" {
		t.Fatalf("a.fb2 = %q err=%v", a, err)
	}
	b, err := os.ReadFile(filepath.Join(root, "b.fb2"))
	if err != nil || string(b) != "789012" {
		t.Fatalf("b.fb2 = %q err=%v", b, err)
	}
	entries, _ := os.ReadDir(root)
	for _, en := range entries {
		if strings.HasSuffix(en.Name(), ".torrent-tmp") {
			t.Fatalf("temp file left behind: %s", en.Name())
		}
	}
}

func TestCleanupStaging(t *testing.T) {
	tmp := t.TempDir()
	staging := filepath.Join(tmp, "staging")
	cur := strings.Repeat("a", 40)
	old := strings.Repeat("b", 40)
	for _, d := range []string{
		filepath.Join(staging, cur, "pieces", "000"),
		filepath.Join(staging, old),
		filepath.Join(staging, "keepme"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(staging, cur, "pieces", "000", "5"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng, _, _, _, _ := newTestEngine(t)
	eng.cleanupStaging(staging, cur)
	if _, err := os.Stat(filepath.Join(staging, cur, "pieces")); !os.IsNotExist(err) {
		t.Fatalf("current pieces dir should be removed, err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(staging, old)); !os.IsNotExist(err) {
		t.Fatalf("old hash dir should be removed, err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(staging, "keepme")); err != nil {
		t.Fatalf("non-hash dir must remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staging, "notes.txt")); err != nil {
		t.Fatalf("files must remain: %v", err)
	}
}

type blockingFetcher struct {
	entered chan struct{}
	release chan struct{}
	meta    *TorrentInfo
}

func (f *blockingFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
	close(f.entered)
	<-f.release
	return f.meta, nil
}

func TestEngineResyncGivesUpWhenContextDone(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("c", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	blocker := &blockingFetcher{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		meta:    &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8},
	}
	eng.SetFetcher(blocker)

	syncDone := make(chan error, 1)
	go func() { syncDone <- eng.SyncNow(context.Background()) }()
	<-blocker.entered

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := eng.Resync(ctx)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Resync err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Resync waited %s for a context that is already done", elapsed)
	}

	close(blocker.release)
	if err := <-syncDone; err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
}

type stepFetcher struct {
	steps   []int64
	delay   time.Duration
	meta    *TorrentInfo
	observe func()
}

func (f stepFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
	for _, d := range f.steps {
		if req.Progress != nil {
			req.Progress(d, f.meta.TotalSize, 4)
		}
		if f.observe != nil {
			f.observe()
		}
		time.Sleep(f.delay)
	}
	return f.meta, nil
}

func TestEngineStatusReportsDownloadSpeed(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("d", 40)
	meta := &TorrentInfo{
		InfoHash: hash, Name: "Pack", PieceLength: 8,
		Files:     []TorrentFile{{Path: "sub/book.fb2", Size: 5}},
		TotalSize: 1000,
	}
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))

	var seen []float64
	eng.SetFetcher(stepFetcher{
		steps: []int64{0, 100, 200}, delay: 60 * time.Millisecond, meta: meta,
		observe: func() { seen = append(seen, eng.Status().State.Speed) },
	})
	if err := eng.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if len(seen) < 2 {
		t.Fatalf("observed %d samples, want >= 2", len(seen))
	}
	if seen[len(seen)-1] <= 0 {
		t.Fatalf("speed during download = %v, want > 0", seen[len(seen)-1])
	}
	if got := eng.Status().State.Speed; got != 0 {
		t.Fatalf("speed after sync = %v, want 0", got)
	}
}

// gateFetcher держит синхронизацию на stages, чтобы тест увидел состояние
// между «метаданных нет» и «метаданные пришли».
type gateFetcher struct {
	meta      *TorrentInfo
	entered   chan struct{}
	peered    chan struct{}
	metaGate  chan struct{}
	metaReady chan struct{}
	release   chan struct{}
}

func (g *gateFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
	close(g.entered)
	if req.WaitPeers != nil {
		req.WaitPeers(7)
	}
	close(g.peered)
	<-g.metaGate
	if req.MetaReady != nil {
		req.MetaReady()
	}
	close(g.metaReady)
	<-g.release
	return g.meta, nil
}

func TestEngineSyncReportsSearchingUntilMetadata(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("e", 40)
	gate := &gateFetcher{
		meta:      &TorrentInfo{InfoHash: hash, Name: "Pack", PieceLength: 8},
		entered:   make(chan struct{}),
		peered:    make(chan struct{}),
		metaGate:  make(chan struct{}),
		metaReady: make(chan struct{}),
		release:   make(chan struct{}),
	}
	eng.SetFetcher(gate)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))

	errCh := make(chan error, 1)
	go func() { errCh <- eng.SyncNow(context.Background()) }()

	<-gate.entered
	if got := eng.loadState().Status; got != StatusSearching {
		t.Fatalf("status without metadata = %q, want %q", got, StatusSearching)
	}
	<-gate.peered
	state := eng.loadState()
	if state.Status != StatusSearching || state.Peers != 7 {
		t.Fatalf("state while waiting = %+v", state)
	}
	close(gate.metaGate)
	<-gate.metaReady
	if got := eng.loadState().Status; got != StatusVerifying {
		t.Fatalf("status with metadata = %q, want %q", got, StatusVerifying)
	}
	close(gate.release)
	if err := <-errCh; err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if got := eng.loadState().Status; got != StatusDone {
		t.Fatalf("final status = %q, want %q", got, StatusDone)
	}
}
