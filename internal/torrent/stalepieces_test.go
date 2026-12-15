package torrent

import (
	"context"
	"crypto/sha1"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePieceFile(t *testing.T, piecesDir string, idx int, data []byte) {
	t.Helper()
	path := storeFilePath(piecesDir, idx)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func pieceHash(data []byte) []byte {
	h := sha1.Sum(data)
	return h[:]
}

func captureLogger() (*slog.Logger, *syncLogBuf) {
	var buf syncLogBuf
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

func TestUnprovenPiecesAndFreshSet(t *testing.T) {
	tmp := t.TempDir()
	s := newPieceStore(t, filepath.Join(tmp, "pieces"), 256, 256*4)
	s.inStore[0] = true
	s.inStore[1] = true
	s.inStore[2] = true
	s.MarkVerified(1)

	got := s.UnprovenPieces([]int{0, 1, 2, 3})
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Fatalf("unproven = %v, want [0 2]", got)
	}
	set := s.FreshSet(4)
	if len(set) != 4 || !set[1] || set[0] || set[2] || set[3] {
		t.Fatalf("fresh set = %v, want only index 1", set)
	}
	if !s.IsFresh(1) || s.IsFresh(0) {
		t.Fatal("IsFresh disagrees with FreshSet")
	}
}

func TestQuarantineStaleDropsPieceFromStore(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	s := newPieceStore(t, piecesDir, 256, 256*4)
	writePieceFile(t, piecesDir, 5, make([]byte, 256))
	s.inStore[5] = true
	s.MarkVerified(5)

	s.QuarantineStale(5, errors.New("piece content does not match the torrent"))

	if s.inStore[5] {
		t.Fatal("quarantined piece must leave the store")
	}
	if s.IsFresh(5) {
		t.Fatal("quarantined piece must lose its proven mark")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 5)); !os.IsNotExist(err) {
		t.Fatalf("piece file must be gone: %v", err)
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 5) + ".bad"); err != nil {
		t.Fatalf("quarantined copy missing: %v", err)
	}
	// Повторный вызов не должен падать: пьесы уже нет на складе.
	s.QuarantineStale(5, errors.New("again"))
}

func TestCheckStalePiecesQuarantinesCorruptPiece(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	good := makePattern(pieceLen)
	bad := make([]byte, pieceLen)
	for i := range bad {
		bad[i] = 0xff
	}
	writePieceFile(t, piecesDir, 0, good)
	writePieceFile(t, piecesDir, 1, bad)
	writePieceFile(t, piecesDir, 2, good[:100])

	meta := &TorrentInfo{
		PieceLength: pieceLen,
		PieceCount:  3,
		TotalSize:   pieceLen * 3,
		// Раздача требует good на всех трёх позициях: файл первой пьесы совпадает,
		// вторая подменена, третья укорочена.
		PieceHashes: append(append(pieceHash(good), pieceHash(good)...), pieceHash(good)...),
	}
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen*3)
	s.inStore[0] = true
	s.inStore[1] = true
	s.inStore[2] = true
	log, buf := captureLogger()
	s.log = log

	quarantined, err := checkStalePieces(context.Background(), s, meta, []int{0, 1, 2})
	if err != nil {
		t.Fatalf("checkStalePieces: %v", err)
	}
	if quarantined != 2 {
		t.Fatalf("quarantined = %d, want 2", quarantined)
	}
	if !s.IsFresh(0) {
		t.Fatal("piece with a matching hash must be marked proven")
	}
	if s.inStore[1] {
		t.Fatal("piece with a wrong hash must leave the store")
	}
	if s.inStore[2] {
		t.Fatal("short piece must leave the store")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 1) + ".bad"); err != nil {
		t.Fatalf("corrupt piece not quarantined: %v", err)
	}
	logs := buf.String()
	if !strings.Contains(logs, "dropped stale piece") {
		t.Fatalf("no quarantine log line: %s", logs)
	}
	if !strings.Contains(logs, "staged pieces pre-checked") {
		t.Fatalf("no summary log line: %s", logs)
	}
}

func TestCheckStalePiecesLeavesProvenPieceAlone(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	good := makePattern(pieceLen)
	bad := make([]byte, pieceLen)
	for i := range bad {
		bad[i] = 0xff
	}
	writePieceFile(t, piecesDir, 0, good)
	writePieceFile(t, piecesDir, 1, bad)

	meta := &TorrentInfo{
		PieceLength: pieceLen,
		PieceCount:  2,
		TotalSize:   pieceLen * 2,
		PieceHashes: append(pieceHash(good), pieceHash(good)...),
	}
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen*2)
	s.inStore[0] = true
	s.inStore[1] = true
	s.MarkVerified(0)
	// Доказанная пьеса больше не сверяется: содержимое её файла может быть чем
	// угодно, предпроверка её трогать не должна.
	if err := os.WriteFile(storeFilePath(piecesDir, 0), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	f := NewAnacrolixFetcher(discardLogger())
	t.Cleanup(f.Close)
	layouts := buildLayouts([]TorrentFile{{Path: "Pack/a.fb2", Size: pieceLen * 2}}, "Pack")

	if err := f.precheckStaged(context.Background(), s, meta, layouts, []int{0}); err != nil {
		t.Fatalf("precheckStaged: %v", err)
	}
	if !s.inStore[0] || !s.IsFresh(0) {
		t.Fatal("proven piece must stay in the store untouched")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 0) + ".bad"); !os.IsNotExist(err) {
		t.Fatalf("proven piece must not be quarantined: %v", err)
	}
	if s.inStore[1] {
		t.Fatal("the unproven corrupt piece must be quarantined")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 1) + ".bad"); err != nil {
		t.Fatalf("corrupt piece not quarantined: %v", err)
	}
}

func TestCheckStalePiecesSkipsEmptyStore(t *testing.T) {
	tmp := t.TempDir()
	s := newPieceStore(t, filepath.Join(tmp, "pieces"), 256, 256*2)
	meta := &TorrentInfo{PieceLength: 256, PieceCount: 2, TotalSize: 512, PieceHashes: make([]byte, 40)}
	n, err := checkStalePieces(context.Background(), s, meta, nil)
	if err != nil || n != 0 {
		t.Fatalf("checkStalePieces on an empty candidate list: n=%d err=%v", n, err)
	}
	// Без хэшей в метаданных сверять нечего.
	meta.PieceHashes = nil
	s.inStore[0] = true
	n, err = checkStalePieces(context.Background(), s, meta, []int{0})
	if err != nil || n != 0 {
		t.Fatalf("checkStalePieces without hashes: n=%d err=%v", n, err)
	}
	if !s.inStore[0] {
		t.Fatal("piece must stay in the store when there is nothing to compare with")
	}
}

func TestCheckStalePiecesRespectsContext(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "pieces")
	const pieceLen = 256
	writePieceFile(t, piecesDir, 0, make([]byte, pieceLen))
	meta := &TorrentInfo{PieceLength: pieceLen, PieceCount: 1, TotalSize: pieceLen, PieceHashes: make([]byte, 20)}
	s := newPieceStore(t, piecesDir, pieceLen, pieceLen)
	s.inStore[0] = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := checkStalePieces(ctx, s, meta, []int{0}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !s.inStore[0] {
		t.Fatal("cancelled pre-check must not quarantine anything")
	}
}

func TestScanStoreFillsStoreFromDisk(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "ih", "pieces")
	writePieceFile(t, piecesDir, 0, makePattern(256))
	writePieceFile(t, piecesDir, 1, make([]byte, 10))
	s := &libStorage{piecesDir: piecesDir, log: discardLogger()}

	s.ScanStore(tmp, "ih", 256, 512)

	if !s.inStore[0] {
		t.Fatal("complete piece must enter the store")
	}
	if s.inStore[1] {
		t.Fatal("short piece must not enter the store")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 1) + ".bad"); err != nil {
		t.Fatalf("short piece not quarantined: %v", err)
	}
}

// Битые метаданные не должны превращать предпроверку в массовый карантин: без
// длины пьесы ожидаемый размер не вычислить, и walkStore увёл бы в .bad всё.
func TestScanStoreIgnoresBrokenPieceLength(t *testing.T) {
	tmp := t.TempDir()
	piecesDir := filepath.Join(tmp, "ih", "pieces")
	writePieceFile(t, piecesDir, 0, makePattern(256))
	s := &libStorage{piecesDir: piecesDir, log: discardLogger()}

	s.ScanStore(tmp, "ih", 0, 0)

	if _, err := os.Stat(storeFilePath(piecesDir, 0)); err != nil {
		t.Fatalf("piece file must be left alone: %v", err)
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 0) + ".bad"); !os.IsNotExist(err) {
		t.Fatalf("piece must not be quarantined: %v", err)
	}
	if len(s.inStore) != 0 {
		t.Fatalf("store must stay empty, got %v", s.inStore)
	}
}

func stalePieceMeta(t *testing.T) (*TorrentInfo, []byte) {
	t.Helper()
	a := []byte("0123456789")
	b := []byte("abcdefghij")
	meta := &TorrentInfo{
		Name:        "Pack",
		PieceLength: 10,
		PieceCount:  2,
		TotalSize:   20,
		Files: []TorrentFile{
			{Path: "Pack/a.fb2", Size: 10},
			{Path: "Pack/b.fb2", Size: 10},
		},
		Changed:     []string{"a.fb2", "b.fb2"},
		PieceHashes: append(pieceHash(a), pieceHash(b)...),
	}
	return meta, append(a, b...)
}

func TestVerifyPlacedHashesOnlyUnprovenPieces(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "lib")
	meta, _ := stalePieceMeta(t)
	writeLibFile(t, root, "a.fb2", "0123456789")
	writeLibFile(t, root, "b.fb2", "abcdefghij")
	log, buf := captureLogger()

	if err := verifyPlaced(context.Background(), meta, root, log); err != nil {
		t.Fatalf("verifyPlaced on good data: %v", err)
	}
	if !strings.Contains(buf.String(), "to_check=2") {
		t.Fatalf("both pieces must be hashed without proof: %s", buf.String())
	}

	// Пьеса a.fb2 доказана в сессии: пересчитывать надо только b.fb2.
	meta.FreshPieces = []bool{true, false}
	buf.buf.Reset()
	writeLibFile(t, root, "b.fb2", "abcdefghIX")
	err := verifyPlaced(context.Background(), meta, root, log)
	if err == nil {
		t.Fatal("verifyPlaced must still catch corruption in an unproven piece")
	}
	if !strings.Contains(err.Error(), "files: b.fb2") {
		t.Fatalf("error must name the affected file: %v", err)
	}
	if !strings.Contains(buf.String(), "to_check=1") {
		t.Fatalf("only the unproven piece must be hashed: %s", buf.String())
	}

	// Доказаны обе пьесы: пересчитывать нечего, проверка проходит по складу.
	meta.FreshPieces = []bool{true, true}
	buf.buf.Reset()
	if err := verifyPlaced(context.Background(), meta, root, log); err != nil {
		t.Fatalf("verifyPlaced with all pieces proven: %v", err)
	}
	if !strings.Contains(buf.String(), "proven=2") || !strings.Contains(buf.String(), "to_check=0") {
		t.Fatalf("log must report the skip: %s", buf.String())
	}
}

func TestVerifyPlacedReportsEveryAffectedFile(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "lib")
	a := makePattern(100)
	b := makePattern(100)
	c := makePattern(100)
	meta := &TorrentInfo{
		Name:        "Pack",
		PieceLength: 100,
		PieceCount:  3,
		TotalSize:   300,
		Files: []TorrentFile{
			{Path: "Pack/a.fb2", Size: 100},
			{Path: "Pack/b.fb2", Size: 100},
			{Path: "Pack/c.fb2", Size: 100},
		},
		Changed:     []string{"a.fb2", "b.fb2", "c.fb2"},
		PieceHashes: append(append(pieceHash(a), pieceHash(b)...), pieceHash(c)...),
	}
	writeLibFile(t, root, "a.fb2", "0123456789")
	writeLibFile(t, root, "b.fb2", "0123456789")
	writeLibFile(t, root, "c.fb2", string(c))
	log, buf := captureLogger()

	err := verifyPlaced(context.Background(), meta, root, log)
	if err == nil {
		t.Fatal("verifyPlaced must fail on corrupt data")
	}
	if !strings.Contains(err.Error(), "files: a.fb2, b.fb2") {
		t.Fatalf("error must name both corrupt files: %v", err)
	}
	if strings.Contains(err.Error(), "c.fb2") {
		t.Fatalf("healthy file must not be named: %v", err)
	}
	if !strings.Contains(buf.String(), "pieces=2") {
		t.Fatalf("log must count bad pieces: %s", buf.String())
	}
}

func TestJoinStringsTruncatesLongLists(t *testing.T) {
	if got := joinStrings(nil, 3); got != "" {
		t.Fatalf("joinStrings(nil) = %q", got)
	}
	if got := joinStrings([]string{"a", "b"}, 3); got != "a, b" {
		t.Fatalf("joinStrings short = %q", got)
	}
	if got := joinStrings([]string{"a", "b", "c", "d"}, 2); got != "a, b, ... and 2 more" {
		t.Fatalf("joinStrings long = %q", got)
	}
	if got := joinInts([]int{7, 8, 9}, 2); got != "7, 8, ... and 1 more" {
		t.Fatalf("joinInts long = %q", got)
	}
}

func TestPlacedMismatchFilesIgnoresHealthyAndEmpty(t *testing.T) {
	layouts := []fileLayout{
		{Rel: "a.fb2", Off: 0, Length: 10},
		{Rel: "empty.fb2", Off: 10, Length: 0},
		{Rel: "b.fb2", Off: 10, Length: 10},
	}
	changed := map[string]bool{"a.fb2": true, "empty.fb2": true, "b.fb2": true}
	got := placedMismatchFiles(layouts, changed, 10, 2, []int{1})
	if len(got) != 1 || got[0] != "b.fb2" {
		t.Fatalf("mismatch files = %v, want [b.fb2]", got)
	}
}

func TestAssemblerCountsLibraryFallbacks(t *testing.T) {
	tmp := t.TempDir()
	staging := filepath.Join(tmp, "staging")
	root := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.fb2"), []byte("789012"), 0o644); err != nil {
		t.Fatal(err)
	}
	piecesDir := filepath.Join(staging, "ih", "pieces")
	writePieceFile(t, piecesDir, 0, []byte("12345678"))
	meta := &TorrentInfo{
		InfoHash: "ih", Name: "Pack", PieceLength: 8,
		Files: []TorrentFile{
			{Path: "Pack/a.fb2", Size: 6},
			{Path: "Pack/b.fb2", Size: 6},
		},
		TotalSize: 12,
		Changed:   []string{"a.fb2", "b.fb2"},
	}
	layouts := buildLayouts(meta.Files, topDir(meta))
	log, buf := captureLogger()
	a := newAssembler(piecesDir, layouts, root, meta, log)

	for _, l := range layouts {
		tmpPath := filepath.Join(root, l.Rel+".tmp")
		if err := a.file(l, tmpPath); err != nil {
			t.Fatalf("assemble %s: %v", l.Rel, err)
		}
		if err := os.Rename(tmpPath, filepath.Join(root, l.Rel)); err != nil {
			t.Fatal(err)
		}
	}
	if a.fallbacks != 1 {
		t.Fatalf("fallbacks = %d, want 1 (piece 1 is read from the library)", a.fallbacks)
	}
	logs := buf.String()
	if n := strings.Count(logs, "piece missing in staging, reading from library"); n != 1 {
		t.Fatalf("fallback logged %d times, want 1: %s", n, logs)
	}
	if !strings.Contains(logs, "level=WARN") {
		t.Fatalf("first fallback must be a warning: %s", logs)
	}

	// Второй и последующие случаи — только Debug, чтобы не заваливать лог.
	// склада нет вовсе: a.fb2 берёт piece 0 из библиотеки, b.fb2 — pieces 0 и 1.
	a2 := newAssembler(filepath.Join(tmp, "none"), layouts, root, meta, log)
	buf.buf.Reset()
	for _, l := range layouts {
		tmpPath := filepath.Join(root, l.Rel+".tmp")
		if err := a2.file(l, tmpPath); err != nil {
			t.Fatalf("assemble %s: %v", l.Rel, err)
		}
		os.Rename(tmpPath, filepath.Join(root, l.Rel))
	}
	if a2.fallbacks != 3 {
		t.Fatalf("fallbacks = %d, want 3", a2.fallbacks)
	}
	logs = buf.String()
	if n := strings.Count(logs, "level=WARN"); n != 1 {
		t.Fatalf("only the first fallback must warn, got %d warnings: %s", n, logs)
	}
	if n := strings.Count(logs, "piece missing in staging"); n != 3 {
		t.Fatalf("every fallback must be logged: %s", logs)
	}
}
