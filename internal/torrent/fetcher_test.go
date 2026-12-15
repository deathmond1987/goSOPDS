package torrent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

func makePattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i%251 + 1)
	}
	return b
}

func buildTestTorrent(t *testing.T, dir, announce string, files []TorrentFile, contents map[string][]byte) (string, []byte) {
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
		"announce": announce,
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
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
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
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	m, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v (meta changed=%v), want deadline exceeded", err, m)
	}
}

func TestChangedOrderAndPieceRange(t *testing.T) {
	files := []TorrentFile{
		{Path: "Pack/a.fb2", Size: 5},
		{Path: "Pack/b.fb2", Size: 10},
		{Path: "Pack/empty.fb2", Size: 0},
	}
	layouts := buildLayouts(files, "Pack")
	order := changedOrder(layouts, []string{"b.fb2", "missing.fb2", "a.fb2"})
	if len(order) != 2 || order[0] != 0 || order[1] != 1 {
		t.Fatalf("order = %v, want [0 1]", order)
	}
	if p0, p1 := pieceRangeFor(4, &layouts[0]); p0 != 0 || p1 != 2 {
		t.Fatalf("range(a) = %d,%d; want 0,2", p0, p1)
	}
	if p0, p1 := pieceRangeFor(4, &layouts[1]); p0 != 1 || p1 != 4 {
		t.Fatalf("range(b) = %d,%d; want 1,4", p0, p1)
	}
	if p0, p1 := pieceRangeFor(4, &layouts[2]); p0 != 0 || p1 != 0 {
		t.Fatalf("range(empty) = %d,%d; want 0,0", p0, p1)
	}
	if p0, p1 := pieceRangeFor(0, &layouts[0]); p0 != 0 || p1 != 0 {
		t.Fatalf("range(pieceLen=0) = %d,%d; want 0,0", p0, p1)
	}
}

func TestFetcherSequentialDelta(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	seedData := filepath.Join(tmp, "seed")
	for _, d := range []string{lib, staging, seedData} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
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

	tpath := startTestSwarm(t, tmp, seedData, files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !m.Placed {
		t.Fatal("Placed = false")
	}
	if f.sess != nil {
		t.Fatal("session must not stay cached after files were placed")
	}
	got, err := os.ReadFile(filepath.Join(lib, "b.fb2"))
	if err != nil {
		t.Fatalf("read b.fb2: %v", err)
	}
	if !bytes.Equal(got, b) {
		t.Fatal("b.fb2 content mismatch")
	}
	var remain int
	piecesDir := filepath.Join(staging, m.InfoHash, "pieces")
	_ = filepath.WalkDir(piecesDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			remain++
		}
		return nil
	})
	if remain != 0 {
		t.Fatalf("pieces left in store after placement: %d", remain)
	}
}

// startTestSwarm поднимает локальный трекер и сеющую раздачу: трекер отвечает
// списком пиров, сид отдаёт данные из seedData. Возвращает путь к .torrent с
// announce, указывающим на трекер.
func startTestSwarm(t *testing.T, dir, seedData string, files []TorrentFile, contents map[string][]byte) string {
	t.Helper()
	for p := range contents {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(seedData, p)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, data := range contents {
		if err := os.WriteFile(filepath.Join(seedData, p), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var peers []string
	trackerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/announce", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		list := append([]string(nil), peers...)
		mu.Unlock()
		var compact []byte
		for _, p := range list {
			host, portStr, err := net.SplitHostPort(p)
			if err != nil {
				continue
			}
			ip := net.ParseIP(host)
			port, err := strconv.Atoi(portStr)
			if err != nil || ip == nil || ip.To4() == nil {
				continue
			}
			compact = append(compact, ip.To4()...)
			compact = append(compact, byte(port>>8), byte(port&0xff))
		}
		_, _ = w.Write(bencode(map[string]any{
			"interval": 30,
			"peers":    string(compact),
		}))
	})
	trackerSrv := &http.Server{Handler: mux}
	go func() { _ = trackerSrv.Serve(trackerLn) }()
	t.Cleanup(func() { _ = trackerSrv.Close() })
	announce := "http://" + trackerLn.Addr().String() + "/announce"
	tpath, _ := buildTestTorrent(t, dir, announce, files, contents)

	seedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seedPort := seedLn.Addr().(*net.TCPAddr).Port
	_ = seedLn.Close()
	seedCfg := torrent.NewDefaultClientConfig()
	seedCfg.DataDir = seedData
	seedCfg.NoDHT = true
	seedCfg.Seed = true
	seedCfg.ListenHost = torrent.LoopbackListenHost
	seedCfg.ListenPort = seedPort
	seedClient, err := torrent.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seedClient.Close() })
	mi, err := metainfo.LoadFromFile(tpath)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatal(err)
	}
	seedT, _, err := seedClient.AddTorrentSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-seedT.GotInfo():
	case <-time.After(15 * time.Second):
		t.Fatal("seeder: metadata timeout")
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if seedT.Length() > 0 && seedT.BytesCompleted() >= seedT.Length() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if seedT.BytesCompleted() < seedT.Length() {
		t.Fatal("seeder: data not complete")
	}
	mu.Lock()
	peers = append(peers, fmt.Sprintf("127.0.0.1:%d", seedPort))
	mu.Unlock()
	return tpath
}

// TestFetcherRedownloadsCorruptStagedPiece — сценарий из прода: на складе лежал
// piece-файл правильного размера, но с чужим содержимым, а складу верили по
// размеру. Предпроверка обязана снять такой кусок с хранения до закачки, иначе
// битые байты уезжают в библиотеку, а проверка после раскладки только
// констатирует расхождение.
func TestFetcherRedownloadsCorruptStagedPiece(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	seedData := filepath.Join(tmp, "seed")
	for _, d := range []string{lib, staging, seedData} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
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
	tpath := startTestSwarm(t, tmp, seedData, files, contents)

	mi, err := metainfo.LoadFromFile(tpath)
	if err != nil {
		t.Fatal(err)
	}
	piecesDir := filepath.Join(staging, mi.HashInfoBytes().HexString(), "pieces")
	// b.fb2 лежит на смещении 40000, то есть начинается с piece 2; piece 3
	// принадлежит только ему. Кладём на склад файл правильного размера с чужим
	// содержимым — так выглядит унаследованная портняжка.
	const pieceLen = 16384
	tail := pieceLenFor(int64(len(a)+len(b)), pieceLen, 3)
	if tail <= 0 {
		t.Fatal("test torrent must have a fourth piece")
	}
	corrupt := make([]byte, tail)
	for i := range corrupt {
		corrupt[i] = 0xff
	}
	writePieceFile(t, piecesDir, 3, corrupt)

	var buf syncLogBuf
	f := NewAnacrolixFetcher(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(f.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !m.Placed {
		t.Fatal("Placed = false")
	}
	got, err := os.ReadFile(filepath.Join(lib, "b.fb2"))
	if err != nil {
		t.Fatalf("read b.fb2: %v", err)
	}
	if !bytes.Equal(got, b) {
		t.Fatal("b.fb2 must be re-downloaded and placed correctly")
	}
	logs := buf.String()
	if !strings.Contains(logs, "dropped stale piece") {
		t.Fatalf("corrupt staged piece was not quarantined, log = %s", logs)
	}
	if !strings.Contains(logs, "staged pieces pre-checked") {
		t.Fatalf("pre-check did not report, log = %s", logs)
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 3) + ".bad"); err != nil {
		t.Fatalf("quarantined piece missing: %v", err)
	}
	if len(m.FreshPieces) != m.PieceCount {
		t.Fatalf("FreshPieces = %d pieces, want %d", len(m.FreshPieces), m.PieceCount)
	}
	for p := 2; p < m.PieceCount; p++ {
		if !m.FreshPieces[p] {
			t.Fatalf("piece %d of the placed file must be marked proven", p)
		}
	}
}

func TestAnacrolixFetcherReusesClientBetweenCycles(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	files := []TorrentFile{{Path: "Pack/a.fb2", Size: int64(len(a))}}
	contents := map[string][]byte{"Pack/a.fb2": a}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req := FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib}
	if _, err := f.Fetch(ctx, req); err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	sess := f.sess
	if sess == nil {
		t.Fatal("session must stay cached while nothing was placed")
	}
	if _, err := f.Fetch(ctx, req); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if f.sess != sess {
		t.Fatal("second cycle must reuse the same client instead of rebuilding it")
	}
	f.Close()
	if f.sess != nil {
		t.Fatal("Close must release the cached client")
	}
}

func TestAnacrolixFetcherCloseWhenIdleDoesNotDefeatNextCycle(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	files := []TorrentFile{{Path: "Pack/a.fb2", Size: int64(len(a))}}
	contents := map[string][]byte{"Pack/a.fb2": a}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)

	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req := FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib}
	if _, err := f.Fetch(ctx, req); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if f.sess == nil {
		t.Fatal("Close during idle must not discard the client built by the next cycle")
	}
}

func TestClientSessionOpensStorageOnce(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	files := []TorrentFile{{Path: "Pack/a.fb2", Size: int64(len(a))}}
	contents := map[string][]byte{"Pack/a.fb2": a}
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)

	mi, err := metainfo.LoadFromFile(tpath)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatal(err)
	}
	req := FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib}
	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	sess, err := f.open(sessionKey(spec, req), spec, req)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(sess.close)
	ctx := context.Background()
	if err := sess.openStorage(ctx); err != nil {
		t.Fatalf("first openStorage: %v", err)
	}
	if err := sess.openStorage(ctx); err != nil {
		t.Fatalf("reused session must not try to open storage twice: %v", err)
	}
}

// syncLogBuf — лог, читаемый из другого goroutine: клиент anacrolix пишет в
// него из своих служебных потоков.
type syncLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestFetchSavesMetainfoAndReusesIt(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	metaDir := filepath.Join(tmp, "data", "torrents")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	files := []TorrentFile{{Path: "Pack/a.fb2", Size: int64(len(a))}}
	contents := map[string][]byte{"Pack/a.fb2": a}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var first syncLogBuf
	f := NewAnacrolixFetcher(slog.New(slog.NewTextHandler(&first, nil)))
	t.Cleanup(f.Close)
	saved, err := f.Fetch(ctx, FetchRequest{TorrentPath: tpath, StagingDir: staging, LibraryRoot: lib, MetaDir: metaDir})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	blob, err := os.ReadFile(filepath.Join(metaDir, saved.InfoHash+".torrent"))
	if err != nil {
		t.Fatalf("metainfo not saved: %v", err)
	}
	mi, err := metainfo.Load(bytes.NewReader(blob))
	if err != nil {
		t.Fatalf("parse saved metainfo: %v", err)
	}
	if got := mi.HashInfoBytes().HexString(); got != saved.InfoHash {
		t.Fatalf("saved infohash = %s, want %s", got, saved.InfoHash)
	}

	var second syncLogBuf
	f.Close()
	f2 := NewAnacrolixFetcher(slog.New(slog.NewTextHandler(&second, nil)))
	t.Cleanup(f2.Close)
	got, err := f2.Fetch(ctx, FetchRequest{
		Magnet: magnetFor(saved.InfoHash), StagingDir: staging, LibraryRoot: lib, MetaDir: metaDir,
	})
	if err != nil {
		t.Fatalf("Fetch with magnet: %v", err)
	}
	logs := second.String()
	if !strings.Contains(logs, "reusing saved metainfo") {
		t.Fatalf("saved metainfo not reused, log = %s", logs)
	}
	if strings.Contains(logs, "waiting for metadata") {
		t.Fatalf("waited for metadata despite saved copy, log = %s", logs)
	}
	if len(got.Changed) != 0 || got.TotalSize != int64(len(a)) {
		t.Fatalf("meta = changed %v total %d", got.Changed, got.TotalSize)
	}
}

func TestFetchIgnoresForeignSavedMetainfo(t *testing.T) {
	tmp := t.TempDir()
	lib := filepath.Join(tmp, "lib")
	staging := filepath.Join(tmp, "staging")
	metaDir := filepath.Join(tmp, "data", "torrents")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	a := makePattern(40000)
	files := []TorrentFile{{Path: "Pack/a.fb2", Size: int64(len(a))}}
	contents := map[string][]byte{"Pack/a.fb2": a}
	if err := os.WriteFile(filepath.Join(lib, "a.fb2"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	tpath, _ := buildTestTorrent(t, tmp, "", files, contents)
	other := strings.Repeat("b", 40)
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(tpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, other+".torrent"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadMetainfo(metaDir, other); ok {
		t.Fatal("foreign metainfo must not be accepted under another infohash")
	}

	var buf syncLogBuf
	f := NewAnacrolixFetcher(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(f.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := f.Fetch(ctx, FetchRequest{
		Magnet: magnetFor(other), StagingDir: staging, LibraryRoot: lib, MetaDir: metaDir,
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded while waiting for peers", err)
	}
}
