package torrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

const bucketName = "torrent"

const (
	StatusIdle        = "idle"
	StatusSearching   = "searching"
	StatusVerifying   = "verifying"
	StatusFetching    = "fetching"
	StatusPlacing     = "placing"
	StatusDone        = "done"
	StatusStopped     = "stopped"
	StatusInterrupted = "interrupted"
	StatusError       = "error"
)

type stateDoc struct {
	InfoHash   string  `json:"infohash,omitempty"`
	Status     string  `json:"status"`
	Name       string  `json:"name,omitempty"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
	Peers      int     `json:"peers"`
	LastSync   string  `json:"last_sync,omitempty"`
	Error      string  `json:"error,omitempty"`
	UpdatedAt  int64   `json:"updated_at,omitempty"`
	Speed      float64 `json:"speed,omitempty"`
}

type Status struct {
	Prune           bool     `json:"prune"`
	HasMagnet       bool     `json:"has_magnet"`
	TorrentPath     string   `json:"torrent_path,omitempty"`
	StagingDir      string   `json:"staging_dir"`
	ProxyConfigured bool     `json:"proxy_configured"`
	State           stateDoc `json:"state"`
}

type torrentSettings struct {
	magnet      string
	torrentPath string
	prune       bool
	dir         string
	proxy       string
}

func loadTorrentSettings(st *store.Store) torrentSettings {
	s := torrentSettings{prune: true}
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketNameSettings))
		get := func(key string, dst *string) {
			if v := b.Get([]byte(key)); v != nil {
				var rec store.Setting
				if json.Unmarshal(v, &rec) == nil {
					*dst = rec.Value
				}
			}
		}
		get("GOSOPDS_TORRENT_MAGNET", &s.magnet)
		get("GOSOPDS_TORRENT_TORRENT", &s.torrentPath)
		get("GOSOPDS_TORRENT_DIR", &s.dir)
		get("GOSOPDS_PROXY", &s.proxy)
		if v := b.Get([]byte("GOSOPDS_TORRENT_PRUNE")); v != nil {
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				s.prune = rec.Value != "false"
			}
		}
		return nil
	})
	return s
}

const bucketNameSettings = "settings"

const (
	syncBackoffBase    = 30 * time.Second
	syncBackoffCap     = 15 * time.Minute
	progressWriteEvery = 5 * time.Second
	speedWindowSec     = 10.0
	speedStaleAfter    = 15 * time.Second
)

type FetchRequest struct {
	Magnet      string
	TorrentPath string
	StagingDir  string
	LibraryRoot string
	Proxy       string
	Cache       *PieceCache
	// MetaDir каталог сохранённых .torrent-файлов: полученный раз от магнита
	// метаданные не нужно выменивать у пиров заново после каждого перезапуска.
	MetaDir string
	// MetaReady вызывается, когда метаданные получены: до этого момента
	// сверять библиотеку не с чем, и статус «проверяет» был бы неправдой.
	MetaReady func()
	// WaitPeers вызывается раз в минуту, пока метаданные не получены: карточка
	// показывает найденных пиров вместо нуля.
	WaitPeers      func(peers int)
	VerifyProgress func(done, total int64)
	Progress       func(downloaded, total int64, peers int)
}

type Fetcher interface {
	Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error)
}

type Engine struct {
	st      *store.Store
	cfg     config.Config
	log     *slog.Logger
	scan    func(source string)
	fetcher Fetcher
	cache   *PieceCache

	mu       sync.Mutex
	cancelFn context.CancelFunc
	syncDone chan struct{}

	syncErrors   int
	backoffUntil time.Time

	progBytes int64
	progAt    time.Time
	speed     float64
}

func NewEngine(st *store.Store, cfg config.Config, log *slog.Logger) *Engine {
	return &Engine{st: st, cfg: cfg, log: log, fetcher: NewAnacrolixFetcher(log), cache: &PieceCache{st: st}}
}

func (e *Engine) SetScanCallback(fn func(source string)) { e.scan = fn }

func (e *Engine) SetFetcher(f Fetcher) { e.fetcher = f }

func (e *Engine) StagingDir(s torrentSettings) string {
	if s.dir != "" {
		return s.dir
	}
	return filepath.Join(e.cfg.RootLib, config.IncompleteDirName)
}

// metaDir каталог сохранённых .torrent-файлов. Он в DataDir, а не в staging:
// staging вычищается после успешной синхронизации.
func (e *Engine) metaDir() string {
	if e.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(e.cfg.DataDir, "torrents")
}

func (e *Engine) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			e.tick(ctx)
		}
	}
}

func (e *Engine) tick(ctx context.Context) {
	s := loadTorrentSettings(e.st)
	if s.magnet == "" && s.torrentPath == "" {
		return
	}
	if e.backoffActive() {
		return
	}
	e.mu.Lock()
	running := e.cancelFn != nil
	e.mu.Unlock()
	if running {
		return
	}
	peek, err := e.peekMeta(s)
	if err != nil {
		e.saveState(stateDoc{Status: StatusError, Error: err.Error()})
		e.noteSyncError()
		e.log.Error("meta parse failed", "error", err)
		return
	}
	state := e.loadState()
	if state.InfoHash == peek.InfoHash && state.Status == StatusStopped {
		return
	}
	if state.InfoHash == peek.InfoHash && state.Status == StatusInterrupted {
		e.log.Info("resuming sync interrupted by shutdown", "infohash", state.InfoHash)
	}
	if state.InfoHash == peek.InfoHash && state.Status == StatusDone {
		// "синхронизировано" — это утверждение о библиотеке, а не о прошлой
		// сессии: файлы могли удалить или усечь между запусками. Сверка по
		// списку файлов и их размерам стоит один stat на файл, поэтому она
		// прогоняется на каждом тике, а полная сверка хэшей — только когда
		// она нашла расхождение.
		tracked, ok := e.loadTracked()
		if ok && e.libraryIntact(tracked) {
			return
		}
		if !ok {
			e.log.Info("tracked file list unreadable, verifying library again")
		} else {
			e.log.Info("library files missing or resized, verifying again",
				"infohash", peek.InfoHash)
		}
	}
	if err := e.runSync(ctx, s, peek); err != nil {
		if !errors.Is(err, context.Canceled) {
			e.noteSyncError()
		}
		e.log.Error("sync failed", "error", err)
	}
}

func (e *Engine) peekMeta(s torrentSettings) (*TorrentInfo, error) {
	if s.torrentPath != "" {
		data, err := os.ReadFile(s.torrentPath)
		if err != nil {
			return nil, fmt.Errorf("torrent: read torrent file: %w", err)
		}
		return ParseTorrent(data)
	}
	if s.magnet != "" {
		m, err := ParseMagnet(s.magnet)
		if err != nil {
			return nil, err
		}
		return &TorrentInfo{InfoHash: m.InfoHash, Name: m.DisplayName}, nil
	}
	return nil, fmt.Errorf("torrent: neither magnet nor torrent path set")
}

func (e *Engine) SyncNow(ctx context.Context) error {
	e.resetSyncErrors()
	s := loadTorrentSettings(e.st)
	peek, err := e.peekMeta(s)
	if err != nil {
		return err
	}
	return e.runSync(ctx, s, peek)
}

func (e *Engine) Stop() bool {
	e.mu.Lock()
	cancel := e.cancelFn
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	e.dropSession()
	return cancel != nil
}

// sessionDropper — фетчеры, которые держат torrent-клиент между циклами.
type sessionDropper interface {
	Close()
}

func (e *Engine) dropSession() {
	if d, ok := e.fetcher.(sessionDropper); ok {
		d.Close()
	}
}

func (e *Engine) Resync(ctx context.Context) error {
	e.Stop()
	if err := e.waitSyncStopped(ctx); err != nil {
		return err
	}
	return e.SyncNow(ctx)
}

func (e *Engine) waitSyncStopped(ctx context.Context) error {
	e.mu.Lock()
	syncDone := e.syncDone
	e.mu.Unlock()
	if syncDone == nil {
		return nil
	}
	select {
	case <-syncDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// cancelStatus разбирает отмену закачки на две разные по смыслу вещи.
// Остановку пользователем отменяет только Engine.Stop, поэтому родительский
// контекст остаётся жив: такое состояние (stopped) тик уважать не должен.
// Остановку процесса отменяет и родительский контекст — закачка не остановлена
// пользователем, а прервана выключением, и после перезапуска должна
// продолжиться сама (interrupted). Для не-отмены возвращает "".
func cancelStatus(ctx context.Context, err error) string {
	if err == nil || !errors.Is(err, context.Canceled) {
		return ""
	}
	if ctx.Err() != nil {
		return StatusInterrupted
	}
	return StatusStopped
}

func (e *Engine) backoffActive() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Now().Before(e.backoffUntil)
}

func (e *Engine) noteSyncError() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.syncErrors++
	delay := syncBackoffBase
	for i := 1; i < e.syncErrors && delay < syncBackoffCap; i++ {
		delay *= 2
	}
	if delay > syncBackoffCap {
		delay = syncBackoffCap
	}
	e.backoffUntil = time.Now().Add(delay)
}

func (e *Engine) resetSyncErrors() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.syncErrors = 0
	e.backoffUntil = time.Time{}
}

type progressGate struct {
	mu   sync.Mutex
	last time.Time
}

func (g *progressGate) allow(every time.Duration) bool {
	return g.allowAt(time.Now(), every)
}

func (g *progressGate) allowAt(now time.Time, every time.Duration) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Sub(g.last) < every {
		return false
	}
	g.last = now
	return true
}

func (e *Engine) runSync(ctx context.Context, s torrentSettings, peek *TorrentInfo) error {
	e.mu.Lock()
	if e.cancelFn != nil {
		e.mu.Unlock()
		return fmt.Errorf("torrent sync already running")
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped := make(chan struct{})
	e.cancelFn = cancel
	e.syncDone = stopped
	e.progBytes, e.progAt, e.speed = 0, time.Time{}, 0
	var verifyGate, downloadGate progressGate
	e.mu.Unlock()
	defer func() {
		e.resetProgress()
		e.mu.Lock()
		e.cancelFn = nil
		e.syncDone = nil
		e.mu.Unlock()
		close(stopped)
	}()

	staging := e.StagingDir(s)
	e.saveState(stateDoc{Status: StatusSearching, InfoHash: peek.InfoHash, Name: peek.Name})
	meta, err := e.fetcher.Fetch(cctx, FetchRequest{
		Magnet:      s.magnet,
		TorrentPath: s.torrentPath,
		StagingDir:  staging,
		LibraryRoot: e.cfg.RootLib,
		Proxy:       s.proxy,
		Cache:       e.cache,
		MetaDir:     e.metaDir(),
		MetaReady: func() {
			e.saveState(stateDoc{Status: StatusVerifying, InfoHash: peek.InfoHash, Name: peek.Name})
		},
		WaitPeers: func(peers int) {
			e.saveState(stateDoc{Status: StatusSearching, InfoHash: peek.InfoHash, Name: peek.Name, Peers: peers})
		},
		VerifyProgress: func(done, total int64) {
			if !verifyGate.allow(progressWriteEvery) {
				return
			}
			e.saveState(stateDoc{Status: StatusVerifying, InfoHash: peek.InfoHash, Name: peek.Name,
				Downloaded: done, Total: total})
		},
		Progress: func(downloaded, total int64, peers int) {
			e.noteProgress(downloaded)
			if !downloadGate.allow(progressWriteEvery) {
				return
			}
			e.saveState(stateDoc{Status: StatusFetching, InfoHash: peek.InfoHash, Name: peek.Name,
				Downloaded: downloaded, Total: total, Peers: peers})
		},
	})
	if err != nil {
		if st := cancelStatus(ctx, err); st != "" {
			e.saveStateKeepProgress(stateDoc{Status: st, InfoHash: peek.InfoHash, Name: peek.Name})
			return err
		}
		e.saveStateKeepProgress(stateDoc{Status: StatusError, InfoHash: peek.InfoHash, Name: peek.Name, Error: err.Error()})
		return fmt.Errorf("torrent: fetch: %w", err)
	}

	if len(meta.Changed) > 0 {
		e.saveState(stateDoc{Status: StatusPlacing, InfoHash: meta.InfoHash, Name: meta.Name,
			Downloaded: meta.TotalSize, Total: meta.TotalSize})
		if !meta.Placed {
			if err := placeChanged(staging, meta, e.cfg.RootLib, e.log); err != nil {
				e.saveStateKeepProgress(stateDoc{Status: StatusError, InfoHash: meta.InfoHash, Name: meta.Name, Error: err.Error()})
				return fmt.Errorf("torrent: place: %w", err)
			}
		}
		if err := verifyPlaced(cctx, meta, e.cfg.RootLib, e.log); err != nil {
			st := cancelStatus(ctx, err)
			doc := stateDoc{Status: StatusError, InfoHash: meta.InfoHash, Name: meta.Name, Error: err.Error()}
			if st != "" {
				doc = stateDoc{Status: st, InfoHash: meta.InfoHash, Name: meta.Name}
			}
			e.saveStateKeepProgress(doc)
			return fmt.Errorf("torrent: verify placed: %w", err)
		}
	}
	e.cleanupStaging(staging, meta.InfoHash)
	if s.prune {
		tracked, _ := e.loadTracked()
		deleted := pruneTracked(tracked, meta, e.cfg.RootLib, e.log)
		for _, p := range deleted {
			e.log.Info("pruned file", "path", p)
		}
	}
	e.saveTracked(meta)
	e.saveState(stateDoc{Status: StatusDone, InfoHash: meta.InfoHash, Name: meta.Name,
		Downloaded: meta.TotalSize, Total: meta.TotalSize, LastSync: store.NowRFC3339()})
	e.log.Info("sync finished", "infohash", meta.InfoHash, "files", len(meta.Files),
		"changed", len(meta.Changed), "bytes", meta.TotalSize)
	if e.scan != nil {
		e.scan("torrent_sync")
	}
	return nil
}

func (e *Engine) loadState() stateDoc {
	var st stateDoc
	_ = e.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		if v := b.Get([]byte("state")); v != nil {
			_ = json.Unmarshal(v, &st)
		}
		return nil
	})
	return st
}

func (e *Engine) saveState(doc stateDoc) {
	doc.UpdatedAt = time.Now().Unix()
	raw, _ := json.Marshal(doc)
	_ = e.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		return b.Put([]byte("state"), raw)
	})
}

// saveStateKeepProgress writes doc but carries over the last known download
// figures when they belong to the same torrent, so a failure does not blank the
// card out to zero bytes.
func (e *Engine) saveStateKeepProgress(doc stateDoc) {
	prev := e.loadState()
	if prev.InfoHash == "" || prev.InfoHash != doc.InfoHash {
		e.saveState(doc)
		return
	}
	if doc.Downloaded == 0 {
		doc.Downloaded = prev.Downloaded
	}
	if doc.Total == 0 {
		doc.Total = prev.Total
	}
	if doc.Peers == 0 {
		doc.Peers = prev.Peers
	}
	if doc.Name == "" {
		doc.Name = prev.Name
	}
	e.saveState(doc)
}

// trackedFile — файл, положенный в библиотеку из раздачи, с ожидаемым размером.
// Размер нужен CheapCheck: без него усечённый или подменённый файл выглядит
// целым, и повторная сверка никогда не запускается.
type trackedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// loadTracked возвращает список файлов раздачи, лежащих в библиотеке. Второй
// результат ложен, если список нечитаем (старый формат без размеров либо
// повреждение): сверять не с чем, поэтому нужна полная сверка заново.
func (e *Engine) loadTracked() ([]trackedFile, bool) {
	var raw []byte
	_ = e.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		raw = b.Get([]byte("files"))
		return nil
	})
	if len(raw) == 0 {
		return nil, false
	}
	var out []trackedFile
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return out, true
}

func (e *Engine) saveTracked(meta *TorrentInfo) {
	top := topDir(meta)
	files := make([]trackedFile, 0, len(meta.Files))
	for _, f := range meta.Files {
		files = append(files, trackedFile{Path: stripTop(top, f.Path), Size: f.Size})
	}
	raw, _ := json.Marshal(files)
	_ = e.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		return b.Put([]byte("files"), raw)
	})
}

// libraryIntact — дешёвая проверка: каждый файл раздачи на месте и не усечён.
// Полная сверка хэшей стоит на terabytes чтения, поэтому её держат для случая,
// когда эта проверка уже что-то нашла.
func (e *Engine) libraryIntact(files []trackedFile) bool {
	for _, f := range files {
		st, err := os.Stat(filepath.Join(e.cfg.RootLib, f.Path))
		if err != nil {
			return false
		}
		if f.Size > 0 && st.Size() != f.Size {
			return false
		}
	}
	return true
}

func (e *Engine) Status() Status {
	s := loadTorrentSettings(e.st)
	state := e.loadState()
	state.Speed = e.currentSpeed()
	return Status{
		Prune:           s.prune,
		HasMagnet:       s.magnet != "",
		TorrentPath:     s.torrentPath,
		StagingDir:      e.StagingDir(s),
		ProxyConfigured: s.proxy != "",
		State:           state,
	}
}

func (e *Engine) noteProgress(downloaded int64) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.progAt.IsZero() || downloaded < e.progBytes {
		e.progBytes, e.progAt = downloaded, now
		return
	}
	dt := now.Sub(e.progAt).Seconds()
	if dt <= 0 {
		return
	}
	inst := float64(downloaded-e.progBytes) / dt
	if e.speed <= 0 {
		e.speed = inst
	} else {
		e.speed += (dt / (dt + speedWindowSec)) * (inst - e.speed)
	}
	e.progBytes, e.progAt = downloaded, now
}

func (e *Engine) resetProgress() {
	e.mu.Lock()
	e.progBytes, e.progAt, e.speed = 0, time.Time{}, 0
	e.mu.Unlock()
}

func (e *Engine) currentSpeed() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.progAt.IsZero() || time.Since(e.progAt) > speedStaleAfter {
		return 0
	}
	return e.speed
}

func topDir(meta *TorrentInfo) string {
	if len(meta.Files) == 0 {
		return ""
	}
	first := meta.Files[0].Path
	i := strings.IndexByte(first, '/')
	if i <= 0 {
		return ""
	}
	top := first[:i]
	for _, f := range meta.Files[1:] {
		j := strings.IndexByte(f.Path, '/')
		if j <= 0 || f.Path[:j] != top {
			return ""
		}
	}
	return top
}

func stripTop(top, p string) string {
	if top == "" {
		return p
	}
	return strings.TrimPrefix(p, top+"/")
}

func placeChanged(staging string, meta *TorrentInfo, root string, log *slog.Logger) error {
	if meta.PieceLength <= 0 {
		return fmt.Errorf("place: bad piece length")
	}
	piecesDir := filepath.Join(staging, meta.InfoHash, "pieces")
	layouts := buildLayouts(meta.Files, topDir(meta))
	a := newAssembler(piecesDir, layouts, root, meta, log)
	byRel := make(map[string]int, len(layouts))
	for i, l := range layouts {
		byRel[l.Rel] = i
	}
	for _, rel := range meta.Changed {
		i, ok := byRel[rel]
		if !ok {
			return fmt.Errorf("place: file not in torrent: %s", rel)
		}
		l := layouts[i]
		if l.Length <= 0 {
			continue
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".torrent-tmp"
		if err := a.file(l, tmp); err != nil {
			os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

// assembler собирает файл библиотеки из piece-файлов на складе. Если куска на
// складе нет, его байты дочитываются из библиотеки — это не ошибка, но и не
// доказательство: такие байты в этой сессии хэшем не сверялись, поэтому
// счётчик fallbacks виден в логе и учитывается при проверке после раскладки.
type assembler struct {
	piecesDir string
	layouts   []fileLayout
	root      string
	meta      *TorrentInfo
	log       *slog.Logger
	fallbacks int
}

func newAssembler(piecesDir string, layouts []fileLayout, root string, meta *TorrentInfo, log *slog.Logger) *assembler {
	if log == nil {
		log = slog.Default()
	}
	return &assembler{piecesDir: piecesDir, layouts: layouts, root: root, meta: meta, log: log}
}

func (a *assembler) file(l fileLayout, tmp string) (err error) {
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	pl := a.meta.PieceLength
	scratch := make([]byte, pl)
	p0 := l.Off / pl
	p1 := (l.Off + l.Length - 1) / pl
	for p := p0; p <= p1; p++ {
		pStart := p * pl
		ovS, ovE := pStart, pStart+pl
		if ovS < l.Off {
			ovS = l.Off
		}
		if ovE > l.Off+l.Length {
			ovE = l.Off + l.Length
		}
		if rerr := a.piece(int(p), scratch); rerr != nil {
			return rerr
		}
		if _, werr := out.WriteAt(scratch[ovS-pStart:ovE-pStart], ovS-l.Off); werr != nil {
			return werr
		}
	}
	return nil
}

func (a *assembler) piece(idx int, buf []byte) error {
	meta := a.meta
	pl := meta.PieceLength
	pLen := pieceLenFor(meta.TotalSize, pl, idx)
	if int64(len(buf)) < pLen {
		return fmt.Errorf("place: piece buffer too small")
	}
	buf = buf[:pLen]
	if f, err := os.Open(storeFilePath(a.piecesDir, idx)); err == nil {
		n, rerr := io.ReadFull(f, buf)
		f.Close()
		if rerr == nil && n == len(buf) {
			return nil
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF && rerr != io.EOF {
			return rerr
		}
	}
	a.noteFallback(idx)
	for i := range buf {
		buf[i] = 0
	}
	gStart := int64(idx) * pl
	gEnd := gStart + int64(len(buf))
	covered := int64(0)
	for i := range a.layouts {
		l := &a.layouts[i]
		if l.Length <= 0 {
			continue
		}
		lo, hi := l.Off, l.Off+l.Length
		if hi <= gStart || lo >= gEnd {
			continue
		}
		ovS, ovE := max64(gStart, lo), min64(gEnd, hi)
		f, err := os.Open(filepath.Join(a.root, l.Rel))
		if err != nil {
			return err
		}
		n, rerr := f.ReadAt(buf[ovS-gStart:ovE-gStart], ovS-l.Off)
		f.Close()
		if rerr != nil && rerr != io.EOF {
			return rerr
		}
		if int64(n) < ovE-ovS {
			return io.ErrUnexpectedEOF
		}
		covered += int64(n)
	}
	if covered != int64(len(buf)) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// noteFallback учит пьесу, дочитанную из библиотеки: первый случай уходит в Warn,
// остальные — в Debug, чтобы не заваливать лог на больших раздачах.
func (a *assembler) noteFallback(idx int) {
	a.fallbacks++
	switch {
	case a.fallbacks == 1:
		a.log.Warn("piece missing in staging, reading from library", "piece", idx,
			"path", storeFilePath(a.piecesDir, idx))
	case a.fallbacks <= 8:
		a.log.Debug("piece missing in staging, reading from library", "piece", idx)
	}
}

func verifyPlaced(ctx context.Context, meta *TorrentInfo, root string, log *slog.Logger) error {
	numPieces := len(meta.PieceHashes) / 20
	if numPieces == 0 || meta.PieceLength <= 0 {
		return nil
	}
	layouts := buildLayouts(meta.Files, topDir(meta))
	changed := make(map[string]bool, len(meta.Changed))
	for _, rel := range meta.Changed {
		changed[rel] = true
	}
	var hashList []int
	inList := make([]bool, numPieces)
	for i := range layouts {
		l := &layouts[i]
		if l.Length <= 0 || !changed[l.Rel] {
			continue
		}
		p0 := l.Off / meta.PieceLength
		p1 := (l.Off + l.Length - 1) / meta.PieceLength
		for p := p0; p <= p1 && p < int64(numPieces); p++ {
			if !inList[p] {
				inList[p] = true
				hashList = append(hashList, int(p))
			}
		}
	}
	if len(hashList) == 0 {
		return nil
	}
	// Пьесы, хэш которых доказан в этой сессии, пересчитывать не нужно: их байты
	// уже сверялись — при загрузке или на складе. Пересчитываем только остальное.
	todo := make([]int, 0, len(hashList))
	proven := 0
	for _, p := range hashList {
		if p < len(meta.FreshPieces) && meta.FreshPieces[p] {
			proven++
			continue
		}
		todo = append(todo, p)
	}
	if log != nil {
		log.Info("verifying placed files", "pieces", len(hashList), "proven", proven, "to_check", len(todo))
	}
	if len(todo) == 0 {
		return nil
	}
	bad, err := hashPlacedPieces(ctx, meta, layouts, todo, root, log)
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		files := placedMismatchFiles(layouts, changed, meta.PieceLength, numPieces, bad)
		if log != nil {
			log.Error("placed files still mismatch the torrent", "infohash", meta.InfoHash,
				"pieces", len(bad), "first", bad[0],
				"bad_pieces", joinInts(bad, 20), "files", joinStrings(files, 10))
		}
		return fmt.Errorf("torrent: %d piece(s) mismatch after placement (first: %d, files: %s)",
			len(bad), bad[0], joinStrings(files, 10))
	}
	if log != nil {
		log.Info("placed files verified", "infohash", meta.InfoHash, "checked", len(todo), "proven", proven)
	}
	return nil
}

// hashPlacedPieces хэширует пьесы изменённых файлов из библиотеки параллельно и
// с прогрессом в логе: этот проход раньше шёл в один поток и молчал, из-за чего
// синк выглядел зависшим на 100%.
func hashPlacedPieces(ctx context.Context, meta *TorrentInfo, layouts []fileLayout, todo []int, root string, log *slog.Logger) ([]int, error) {
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers > len(todo) {
		workers = len(todo)
	}
	chunk := (len(todo) + workers - 1) / workers
	step := len(todo) / 10
	if step < 64 {
		step = 64
	}
	var done atomic.Int64
	var mu sync.Mutex
	bad := make([]int, 0, 4)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * chunk
		if lo >= len(todo) {
			break
		}
		hi := min(lo+chunk, len(todo))
		wg.Add(1)
		go func(list []int) {
			defer wg.Done()
			fc := newFileCache(root, 8)
			defer fc.closeAll()
			scratch := make([]byte, meta.PieceLength)
			local := make([]int, 0, 4)
			for _, p := range list {
				if ctx.Err() != nil {
					break
				}
				if !hashPiece(fc, layouts, meta.PieceHashes, p, meta.PieceLength, meta.TotalSize, scratch) {
					local = append(local, p)
				}
				if d := done.Add(1); d%int64(step) == 0 || d == int64(len(todo)) {
					if log != nil {
						log.Info("verifying placed files", "checked", d, "pieces", len(todo))
					}
				}
			}
			mu.Lock()
			bad = append(bad, local...)
			mu.Unlock()
		}(todo[lo:hi])
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Ints(bad)
	return bad, nil
}

// placedMismatchFiles сопоставляет не совпавшие пьесы с файлами библиотеки: без
// этого по строке «first=16186» непонятно, что именно нужно перекачать.
func placedMismatchFiles(layouts []fileLayout, changed map[string]bool, pieceLen int64, numPieces int, bad []int) []string {
	isBad := make([]bool, numPieces)
	for _, p := range bad {
		if p >= 0 && p < numPieces {
			isBad[p] = true
		}
	}
	var out []string
	for i := range layouts {
		l := &layouts[i]
		if l.Length <= 0 || !changed[l.Rel] {
			continue
		}
		p0 := l.Off / pieceLen
		p1 := (l.Off + l.Length - 1) / pieceLen
		for p := p0; p <= p1 && p < int64(numPieces); p++ {
			if isBad[int(p)] {
				out = append(out, l.Rel)
				break
			}
		}
	}
	return out
}

// joinStrings склеивает список для лога и текста ошибки, обрывая длинный хвост:
// важно назвать пострадавшие файлы, а не вывалить весь список раздачи.
func joinStrings(items []string, limit int) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) > limit {
		return fmt.Sprintf("%s, ... and %d more", strings.Join(items[:limit], ", "), len(items)-limit)
	}
	return strings.Join(items, ", ")
}

func joinInts(items []int, limit int) string {
	strs := make([]string, len(items))
	for i, v := range items {
		strs[i] = strconv.Itoa(v)
	}
	return joinStrings(strs, limit)
}

func (e *Engine) cleanupStaging(staging, infoHash string) {
	if staging == "" {
		return
	}
	_ = os.RemoveAll(filepath.Join(staging, infoHash, "pieces"))
	entries, err := os.ReadDir(staging)
	if err != nil {
		return
	}
	for _, en := range entries {
		if !en.IsDir() {
			continue
		}
		name := en.Name()
		if len(name) == 40 && isHexLower(name) && name != infoHash {
			if err := os.RemoveAll(filepath.Join(staging, name)); err == nil {
				e.log.Info("removed old staging dir", "infohash", name)
			}
		}
	}
}

func isHexLower(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func pruneTracked(tracked []trackedFile, meta *TorrentInfo, root string, log *slog.Logger) []string {
	top := topDir(meta)
	inTorrent := map[string]bool{}
	for _, f := range meta.Files {
		inTorrent[stripTop(top, f.Path)] = true
	}
	var deleted []string
	for _, f := range tracked {
		if inTorrent[f.Path] {
			continue
		}
		full := filepath.Join(root, f.Path)
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			log.Warn("prune failed", "path", f.Path, "error", err)
			continue
		}
		deleted = append(deleted, f.Path)
	}
	return deleted
}
