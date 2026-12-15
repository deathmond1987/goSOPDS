package torrent

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

type libStorage struct {
	stagingDir string
	root       string
	log        *slog.Logger

	mu        sync.Mutex
	have      []bool
	layouts   []fileLayout
	total     int64
	pieceLen  int64
	piecesDir string
	inStore   map[int]bool
	// fresh — пьесы, хэш которых доказан в этой сессии: их байты сверялись с
	// хэшем из торрента либо при загрузке (MarkComplete), либо при
	// предпроверке склада (MarkVerified). Пьесы, унаследованные от прошлых
	// запусков, в этот набор не попадают, пока не проверены: размер файла сам
	// по себе ничего не доказывает.
	fresh   map[int]bool
	handles map[int]*os.File
}

var _ storage.ClientImpl = (*libStorage)(nil)

func newLibStorage(stagingDir, root string, log *slog.Logger) *libStorage {
	if log == nil {
		log = slog.Default()
	}
	return &libStorage{
		stagingDir: stagingDir,
		root:       root,
		log:        log,
		inStore:    map[int]bool{},
		fresh:      map[int]bool{},
		handles:    map[int]*os.File{},
	}
}

func (s *libStorage) SetHave(have []bool) {
	s.mu.Lock()
	s.have = have
	s.mu.Unlock()
}

func (s *libStorage) PiecesReady(p0, p1 int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := p0; p < p1; p++ {
		if s.inStore[p] {
			continue
		}
		if p < 0 || p >= len(s.have) || !s.have[p] {
			return false
		}
	}
	return true
}

func (s *libStorage) FreeUnneeded(needed map[int]bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	freed := 0
	for idx := range s.inStore {
		if needed[idx] {
			continue
		}
		if fh, ok := s.handles[idx]; ok {
			fh.Close()
			delete(s.handles, idx)
		}
		if err := os.Remove(storeFilePath(s.piecesDir, idx)); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("free piece failed", "piece", idx, "error", err)
			continue
		}
		delete(s.inStore, idx)
		freed++
	}
	if freed > 0 {
		s.log.Info("freed unneeded pieces", "count", freed)
	}
	return freed
}

// MarkVerified помечает пьесу доказанной в этой сессии: её байты сверили с
// хэшем из торрента в обход загрузки (предпроверка склада).
func (s *libStorage) MarkVerified(idx int) {
	s.mu.Lock()
	s.setFresh(idx)
	s.mu.Unlock()
}

// setFresh помечает пьесу доказанной в этой сессии. Вызывается под замком.
func (s *libStorage) setFresh(idx int) {
	if s.fresh == nil {
		s.fresh = map[int]bool{}
	}
	s.fresh[idx] = true
}

// IsFresh сообщает, доказан ли хэш пьесы в этой сессии.
func (s *libStorage) IsFresh(idx int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fresh[idx]
}

// FreshSet возвращает набор доказанных пьес длиной numPieces.
func (s *libStorage) FreshSet(numPieces int) []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, numPieces)
	for idx := range s.fresh {
		if idx >= 0 && idx < numPieces {
			out[idx] = true
		}
	}
	return out
}

// UnprovenPieces оставляет в списке только те пьесы, которые лежат на складе,
// но хэш которых в этой сессии не доказан — кандидаты на предпроверку.
func (s *libStorage) UnprovenPieces(idxs []int) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int, 0, len(idxs))
	for _, idx := range idxs {
		if !s.inStore[idx] || s.fresh[idx] {
			continue
		}
		out = append(out, idx)
	}
	return out
}

// QuarantineStale снимает складской piece-файл с хранения: закрывает хэндл,
// убирает отметки inStore/fresh и переименовывает файл в .bad, чтобы пьеса
// была скачана заново вместо того, чтобы уехать в библиотеку битой.
func (s *libStorage) QuarantineStale(idx int, reason error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fh, ok := s.handles[idx]; ok {
		fh.Close()
		delete(s.handles, idx)
	}
	delete(s.fresh, idx)
	if !s.inStore[idx] {
		return
	}
	delete(s.inStore, idx)
	path := storeFilePath(s.piecesDir, idx)
	bad := path + ".bad"
	if err := os.Rename(path, bad); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("quarantine stale piece failed", "piece", idx, "error", err)
		return
	}
	s.log.Warn("dropped stale piece", "piece", idx, "path", bad, "reason", reason)
}

// checkStalePieces не верит складу по одному размеру: piece-файлы, унаследованные
// от прошлых запусков, хэшируются до раскладки. Битые уводятся в .bad и скачиваются
// заново, исправные помечаются доказанными — тогда verifyPlaced их не пересчитывает.
// Возвращает число снятых с хранения пьес.
func checkStalePieces(ctx context.Context, st *libStorage, meta *TorrentInfo, idxs []int) (int, error) {
	if len(idxs) == 0 || meta.PieceLength <= 0 || len(meta.PieceHashes) == 0 {
		return 0, nil
	}
	st.log.Info("pre-checking staged pieces", "count", len(idxs))
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers > len(idxs) {
		workers = len(idxs)
	}
	chunk := (len(idxs) + workers - 1) / workers
	step := len(idxs) / 10
	if step < 64 {
		step = 64
	}
	var done, quarantined atomic.Int64
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * chunk
		if lo >= len(idxs) {
			break
		}
		hi := min(lo+chunk, len(idxs))
		wg.Add(1)
		go func(list []int) {
			defer wg.Done()
			scratch := make([]byte, meta.PieceLength)
			for _, idx := range list {
				if ctx.Err() != nil {
					return
				}
				ok, err := st.pieceHashOK(idx, meta, scratch)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				if ok {
					st.MarkVerified(idx)
				} else {
					st.QuarantineStale(idx, errors.New("piece content does not match the torrent"))
					quarantined.Add(1)
				}
				if d := done.Add(1); d%int64(step) == 0 || d == int64(len(idxs)) {
					st.log.Info("pre-checking staged pieces", "done", d, "total", len(idxs),
						"quarantined", quarantined.Load())
				}
			}
		}(idxs[lo:hi])
	}
	wg.Wait()
	if firstErr != nil {
		return int(quarantined.Load()), firstErr
	}
	if err := ctx.Err(); err != nil {
		return int(quarantined.Load()), err
	}
	st.log.Info("staged pieces pre-checked", "checked", len(idxs), "quarantined", quarantined.Load())
	return int(quarantined.Load()), nil
}

// pieceHashOK сверяет хэш складского piece-файла с хэшем из торрента.
// Первый результат — «байты совпали»; второй — неисправимая ошибка чтения, при
// которой пьесу трогать нельзя. Файла нет или он короче пьесы — это не ошибка,
// а несовпадение: пьесу надо скачать заново.
func (s *libStorage) pieceHashOK(idx int, meta *TorrentInfo, scratch []byte) (bool, error) {
	if idx < 0 || idx*20+20 > len(meta.PieceHashes) {
		return false, nil
	}
	want := pieceLenFor(meta.TotalSize, meta.PieceLength, idx)
	if int64(len(scratch)) < want {
		return false, fmt.Errorf("torrent: piece buffer too small")
	}
	buf := scratch[:want]
	f, err := os.Open(storeFilePath(s.piecesDir, idx))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	n, rerr := io.ReadFull(f, buf)
	_ = f.Close()
	if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
		s.log.Warn("staged piece is short", "piece", idx, "bytes", n, "want", want)
		return false, nil
	}
	if rerr != nil {
		return false, rerr
	}
	sum := sha1.Sum(buf)
	return bytes.Equal(sum[:], meta.PieceHashes[idx*20:idx*20+20]), nil
}

// ScanStore заполняет склад из каталога piece-файлов до открытия хранилища
// anacrolix. Нужно предпроверке: клиент один раз считывает Completion() всех пьес
// при openStorage и дальше запрашивает только то, что сочтено законченным, поэтому
// снятые с хранения piece-файлы обязаны исчезнуть из склада заранее. OpenTorrent
// пересканирует каталог заново, так что повторное сканирование безопасно.
func (s *libStorage) ScanStore(stagingDir, infoHash string, pieceLen, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Без длины пьесы ожидаемый размер файла не вычислить, а walkStore уводит в
	// .bad всё, что не совпало бы с ожиданием: при битых метаданных лучше оставить
	// склад нетронутым, чем переписать его целиком.
	if pieceLen <= 0 || total <= 0 {
		return
	}
	s.piecesDir = filepath.Join(stagingDir, infoHash, "pieces")
	s.pieceLen = pieceLen
	s.total = total
	if err := os.MkdirAll(s.piecesDir, 0o755); err != nil {
		return
	}
	s.inStore = map[int]bool{}
	s.walkStore(s.piecesDir)
}

func (s *libStorage) OpenTorrent(ctx context.Context, info *metainfo.Info, infoHash metainfo.Hash) (storage.TorrentImpl, error) {
	if len(info.Pieces) == 0 {
		return storage.TorrentImpl{}, errors.New("torrent storage: only v1 torrents are supported")
	}
	if info.PieceLength <= 0 {
		return storage.TorrentImpl{}, errors.New("torrent storage: bad piece length")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pieceLen = info.PieceLength
	s.total = info.TotalLength()
	s.layouts = layoutsFromInfo(info)
	s.piecesDir = filepath.Join(s.stagingDir, infoHash.HexString(), "pieces")
	if err := os.MkdirAll(s.piecesDir, 0o755); err != nil {
		return storage.TorrentImpl{}, err
	}
	s.inStore = map[int]bool{}
	s.walkStore(s.piecesDir)
	return storage.TorrentImpl{
		PieceWithHash: func(p metainfo.Piece, _ g.Option[[]byte]) storage.PieceImpl {
			return &libPiece{st: s, idx: p.Index()}
		},
		Close:        s.closeAll,
		CloseWriters: s.closeWriters,
	}, nil
}

func layoutsFromInfo(info *metainfo.Info) []fileLayout {
	name := info.BestName()
	var out []fileLayout
	if len(info.Files) == 0 {
		if info.Length > 0 {
			out = append(out, fileLayout{Rel: name, TPath: name, Off: 0, Length: info.Length})
		}
		return out
	}
	var off int64
	for _, fi := range info.Files {
		rel := strings.Join(fi.BestPath(), "/")
		if rel == "" {
			rel = name
		}
		out = append(out, fileLayout{
			Rel:    rel,
			TPath:  name + "/" + rel,
			Off:    off,
			Length: fi.Length,
		})
		off += fi.Length
	}
	return out
}

func (s *libStorage) walkStore(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			s.walkStore(filepath.Join(dir, e.Name()))
			continue
		}
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		want, ok := s.expectedPieceSize(n)
		if !ok {
			s.quarantinePiece(path, n, errors.New("piece index out of range"))
			continue
		}
		st, err := os.Stat(path)
		if err != nil {
			s.quarantinePiece(path, n, err)
			continue
		}
		if st.Size() != want {
			s.quarantinePiece(path, n, fmt.Errorf("piece file has %d bytes, want %d", st.Size(), want))
			continue
		}
		s.inStore[n] = true
	}
}

func (s *libStorage) expectedPieceSize(idx int) (int64, bool) {
	if s.pieceLen <= 0 || idx < 0 || int64(idx)*s.pieceLen >= s.total {
		return 0, false
	}
	return pieceLenFor(s.total, s.pieceLen, idx), true
}

func (s *libStorage) quarantinePiece(path string, idx int, reason error) {
	bad := path + ".bad"
	if err := os.Rename(path, bad); err != nil {
		return
	}
	s.log.Warn("dropped incomplete piece", "piece", idx, "path", bad, "reason", reason)
}

func (s *libStorage) pieceFileComplete(idx int, f *os.File) bool {
	want, ok := s.expectedPieceSize(idx)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Size() == want
}

func (s *libStorage) closeAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for idx, f := range s.handles {
		f.Close()
		delete(s.handles, idx)
	}
	return nil
}

func (s *libStorage) closeWriters() error {
	return s.closeAll()
}

func (s *libStorage) openStore(idx int) (*os.File, error) {
	path := storeFilePath(s.piecesDir, idx)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
}

type libPiece struct {
	st  *libStorage
	idx int
}

func (p *libPiece) ReadAt(b []byte, off int64) (int, error) {
	st := p.st
	pl := pieceLenFor(st.total, st.pieceLen, p.idx)
	if off < 0 {
		return 0, os.ErrInvalid
	}
	if off >= pl {
		return 0, io.EOF
	}
	if int64(len(b)) > pl-off {
		b = b[:pl-off]
	}
	st.mu.Lock()
	f, ok := st.handles[p.idx]
	if !ok {
		if of, err := os.Open(storeFilePath(st.piecesDir, p.idx)); err == nil {
			f = of
			st.handles[p.idx] = of
			if st.pieceFileComplete(p.idx, of) {
				st.inStore[p.idx] = true
			}
		}
	}
	st.mu.Unlock()
	if f != nil {
		n, err := f.ReadAt(b, off)
		if err == nil || int64(n) == int64(len(b)) {
			return n, err
		}
		if err != nil && err != io.EOF {
			return n, err
		}
	}
	return p.readLibrary(b, int64(p.idx)*st.pieceLen+off)
}

func (p *libPiece) readLibrary(b []byte, gStart int64) (int, error) {
	st := p.st
	gEnd := gStart + int64(len(b))
	if gEnd > st.total {
		gEnd = st.total
	}
	for i := range b {
		b[i] = 0
	}
	covered := int64(0)
	for i := range st.layouts {
		l := &st.layouts[i]
		if l.Length <= 0 {
			continue
		}
		lo, hi := l.Off, l.Off+l.Length
		ovS, ovE := max64(gStart, lo), min64(gEnd, hi)
		if ovS >= ovE {
			continue
		}
		f, err := os.Open(filepath.Join(st.root, l.Rel))
		if err != nil {
			return 0, err
		}
		n, rerr := f.ReadAt(b[ovS-gStart:ovE-gStart], ovS-l.Off)
		f.Close()
		if rerr != nil && rerr != io.EOF {
			return n, rerr
		}
		if int64(n) < ovE-ovS {
			return n, io.ErrUnexpectedEOF
		}
		covered += int64(n)
	}
	want := gEnd - gStart
	if want <= 0 {
		return 0, io.EOF
	}
	if covered != want {
		return int(covered), io.ErrUnexpectedEOF
	}
	if want < int64(len(b)) {
		return int(want), io.EOF
	}
	return len(b), nil
}

func (p *libPiece) WriteAt(b []byte, off int64) (int, error) {
	st := p.st
	if off < 0 {
		return 0, os.ErrInvalid
	}
	st.mu.Lock()
	f, ok := st.handles[p.idx]
	if !ok {
		of, err := st.openStore(p.idx)
		if err != nil {
			st.mu.Unlock()
			return 0, err
		}
		f = of
		st.handles[p.idx] = of
	}
	st.mu.Unlock()
	n, err := f.WriteAt(b, off)
	if err != nil {
		st.log.Warn("piece write failed", "piece", p.idx, "error", err)
	}
	return n, err
}

func (p *libPiece) MarkComplete() error {
	st := p.st
	st.mu.Lock()
	f, ok := st.handles[p.idx]
	st.mu.Unlock()
	if !ok {
		of, err := os.Open(storeFilePath(st.piecesDir, p.idx))
		if err != nil {
			return fmt.Errorf("torrent: piece %d: %w", p.idx, err)
		}
		defer of.Close()
		f = of
	}
	if err := f.Sync(); err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.pieceFileComplete(p.idx, f) {
		return fmt.Errorf("torrent: piece %d is not fully written", p.idx)
	}
	st.inStore[p.idx] = true
	st.setFresh(p.idx)
	return nil
}

func (p *libPiece) MarkNotComplete() error { return nil }

func (p *libPiece) Completion() storage.Completion {
	st := p.st
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.inStore[p.idx] {
		return storage.Completion{Ok: true, Complete: true}
	}
	if p.idx >= 0 && p.idx < len(st.have) && st.have[p.idx] {
		return storage.Completion{Ok: true, Complete: true}
	}
	return storage.Completion{Ok: true, Complete: false}
}

func (p *libPiece) NewReader() (storage.PieceReader, error) {
	return &libPieceReader{p: p}, nil
}

type libPieceReader struct {
	p  *libPiece
	at int64
}

func (r *libPieceReader) Read(b []byte) (int, error) {
	n, err := r.p.ReadAt(b, r.at)
	r.at += int64(n)
	return n, err
}

func (r *libPieceReader) ReadAt(b []byte, off int64) (int, error) {
	return r.p.ReadAt(b, off)
}

func (r *libPieceReader) Close() error { return nil }

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
