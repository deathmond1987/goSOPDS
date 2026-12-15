package scan

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/inpx"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

//go:embed fixtures/genre.json
var genreFixture []byte

const batchSize = 1000

const (
	kindMark = iota
	kindNode
	kindImport
	kindMarkBook
	kindMarkCatalog
	kindImportFiles
)

type Stats struct {
	InpxProcessed   atomic.Int64
	InpxSkipped     atomic.Int64
	InpProcessed    atomic.Int64
	InpSkipped      atomic.Int64
	BooksAdded      atomic.Int64
	BooksUnchanged  atomic.Int64
	BooksDeleted    atomic.Int64
	StaleHealed     atomic.Int64
	BadFiles        atomic.Int64
	ArchivesScanned atomic.Int64
	ArchivesSkipped atomic.Int64
	BadArchives     atomic.Int64
	IgnoredFiles    atomic.Int64
	FilesDone       atomic.Int64
	FilesTotal      atomic.Int64
	Elapsed         time.Duration
}

type task struct {
	Kind     int
	InpxRel  string
	InpxAbs  string
	InpxSize int64
	Entries  []inpx.Entry
	Abs      string
	Name     string
	RelDir   string
	Size     int64
	RelFile  string
	ZipEntry []zipEntryRec
}

const (
	taskInpx = iota
	taskFile
	taskZip
)

type zipEntryRec struct {
	Idx  int
	Name string
	Size int64
}

type batch struct {
	Kind        int
	Marks       []string
	Imp         *importBatch
	Books       []fallbackBook
	Catalog     string
	CatType     int
	CatalogSize int64
}

type fallbackBook struct {
	Filename    string
	Title       string
	Annotation  string
	DocDate     string
	Lang        string
	LangCode    int
	Authors     []string
	Genres      []string
	SeriesTitle string
	SeriesIndex int
	HasSeries   bool
	Size        int64
	Ext         string
}

type importBatch struct {
	InpxRel    string
	InpxSize   int64
	EntryRel   string
	EntrySize  int64
	EntryMtime int64
	Items      []importItem
	// NoStamp — entry не штампуется, если его парсинг завершился ошибкой:
	// на следующем скане запись будет обработана повторно (BUG-73).
	NoStamp bool
}

type importItem struct {
	Folder string
	Rec    *inpx.Record
}

type Scanner struct {
	st       *store.Store
	cfg      config.Config
	langs    map[string]string
	bookExts map[string]bool
	log      *slog.Logger
}

func New(st *store.Store, cfg config.Config, log *slog.Logger) *Scanner {
	if cfg.ScanWorkers < 1 {
		cfg.ScanWorkers = 1
	}
	exts := map[string]bool{}
	for _, e := range strings.Fields(cfg.BookExtensions) {
		exts[strings.ToLower(e)] = true
	}
	return &Scanner{st: st, cfg: cfg, langs: loadLangs(cfg.RootLib), bookExts: exts, log: log}
}

func Run(ctx context.Context, args []string) error {
	cfg := config.Load()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("component", "scan")
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	s := New(st, cfg, log)
	stats, err := s.Scan(ctx)
	printStats(stats)
	return err
}

func (s *Scanner) Scan(ctx context.Context) (*Stats, error) {
	stats := &Stats{}
	start := time.Now()
	scanID := start.UnixNano()

	if err := s.seedGenres(); err != nil {
		return stats, err
	}
	if err := s.st.Update(func(tx *bolt.Tx) error {
		return store.EnsureCatalogPath(tx, ".", store.CatNormal, 0, false)
	}); err != nil {
		return stats, err
	}

	stats.FilesTotal.Store(s.countCandidates(ctx))
	s.log.Info("candidates found", "total", stats.FilesTotal.Load())

	tasks := make(chan task, s.cfg.ScanWorkers*2)
	batches := make(chan batch, 64)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mu sync.Mutex
	var firstErr error
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancel()
	}

	writerErr := make(chan error, 1)
	go func() {
		err := s.writerLoop(cctx, batches, scanID, stats)
		if err != nil {
			fail(err)
		}
		writerErr <- err
	}()

	var wg sync.WaitGroup
	for i := 0; i < s.cfg.ScanWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.workerLoop(cctx, tasks, batches, stats, fail)
		}()
	}

	every := s.cfg.ScanLogEvery
	if every <= 0 {
		every = 5 * time.Second
	}
	progStop := make(chan struct{})
	var progWG sync.WaitGroup
	progWG.Add(1)
	go func() {
		defer progWG.Done()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-progStop:
				return
			case <-cctx.Done():
				return
			case <-tick.C:
				done := stats.FilesDone.Load()
				total := stats.FilesTotal.Load()
				rem := total - done
				if rem < 0 {
					rem = 0
				}
				s.log.Info("scan progress",
					"done", done, "total", total, "remaining", rem,
					"added", stats.BooksAdded.Load(),
					"unchanged", stats.BooksUnchanged.Load(),
					"deleted", stats.BooksDeleted.Load(),
					"bad_files", stats.BadFiles.Load(),
					"elapsed", time.Since(start).Round(time.Millisecond).String())
			}
		}
	}()

	walkErr := s.walkAll(cctx, s.cfg.RootLib, tasks, batches, stats)
	close(tasks)
	wg.Wait()
	close(batches)
	close(progStop)
	progWG.Wait()

	if err := <-writerErr; err != nil {
		return stats, err
	}
	if walkErr != nil {
		return stats, walkErr
	}
	if err := s.finalize(scanID, stats); err != nil {
		return stats, err
	}
	stats.Elapsed = time.Since(start)
	mu.Lock()
	defer mu.Unlock()
	return stats, firstErr
}

func (s *Scanner) seedGenres() error {
	return s.st.Update(func(tx *bolt.Tx) error {
		if store.Count(tx, "genres") > 0 {
			return nil
		}
		var rows []struct {
			Fields store.GenreRec `json:"fields"`
		}
		if err := json.Unmarshal(genreFixture, &rows); err != nil {
			return fmt.Errorf("genre fixture: %w", err)
		}
		gb := tx.Bucket([]byte("genres"))
		for _, r := range rows {
			if r.Fields.Genre == "" {
				continue
			}
			if err := gb.Put([]byte(r.Fields.Genre), toJSON(r.Fields)); err != nil {
				return err
			}
		}
		return nil
	})
}

type dirKey struct {
	Dev uint64
	Ino uint64
}

func statKey(p string) (dirKey, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return dirKey{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return dirKey{}, fmt.Errorf("unsupported stat type")
	}
	return dirKey{Dev: st.Dev, Ino: st.Ino}, nil
}

func (s *Scanner) countCandidates(ctx context.Context) int64 {
	var n int64
	visited := make(map[dirKey]bool)
	queue := []string{s.cfg.RootLib}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			break
		}
		dir := queue[0]
		queue = queue[1:]
		if key, err := statKey(dir); err == nil {
			if visited[key] {
				continue
			}
			visited[key] = true
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var inpxCount int
		var exts []string
		for _, e := range entries {
			name := e.Name()
			if dir == s.cfg.RootLib && name == config.IncompleteDirName {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 {
				target, terr := os.Stat(filepath.Join(dir, name))
				if terr != nil {
					continue
				}
				if target.IsDir() {
					queue = append(queue, filepath.Join(dir, name))
					continue
				}
			} else if e.IsDir() {
				queue = append(queue, filepath.Join(dir, name))
				continue
			}
			if strings.EqualFold(path.Ext(name), ".inpx") {
				inpxCount++
			} else {
				exts = append(exts, strings.ToLower(path.Ext(name)))
			}
		}
		if s.cfg.InpxEnable {
			n += int64(inpxCount)
			if inpxCount > 0 {
				continue
			}
		}
		for _, ext := range exts {
			if ext == ".zip" && s.cfg.ZipScan {
				n++
				continue
			}
			if s.bookExts[ext] {
				n++
			}
		}
	}
	return n
}

func (s *Scanner) walkAll(ctx context.Context, root string, tasks chan<- task, batches chan<- batch, stats *Stats) error {
	fi, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("root library is not a directory: %s", root)
	}
	visited := make(map[dirKey]bool)
	queue := []string{root}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dir := queue[0]
		queue = queue[1:]
		if key, err := statKey(dir); err == nil {
			if visited[key] {
				continue
			}
			visited[key] = true
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			s.log.Warn("read dir", "dir", dir, "err", err)
			continue
		}
		var inpxFiles []os.DirEntry
		var files []os.DirEntry
		for _, e := range entries {
			if dir == root && e.Name() == config.IncompleteDirName {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 {
				target, terr := os.Stat(filepath.Join(dir, e.Name()))
				if terr != nil {
					continue
				}
				if target.IsDir() {
					queue = append(queue, filepath.Join(dir, e.Name()))
					continue
				}
				if strings.EqualFold(filepath.Ext(e.Name()), ".inpx") {
					inpxFiles = append(inpxFiles, e)
				} else {
					files = append(files, e)
				}
				continue
			}
			if e.IsDir() {
				queue = append(queue, filepath.Join(dir, e.Name()))
				continue
			}
			if strings.EqualFold(filepath.Ext(e.Name()), ".inpx") {
				inpxFiles = append(inpxFiles, e)
			} else {
				files = append(files, e)
			}
		}
		if !s.cfg.InpxEnable || len(inpxFiles) == 0 {
			if err := s.collectDir(ctx, dir, root, files, tasks, batches, stats); err != nil {
				return err
			}
			continue
		}
		for _, e := range inpxFiles {
			abs := filepath.Join(dir, e.Name())
			fi, err := os.Stat(abs)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(root, abs)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			s.processInpx(ctx, rel, abs, fi.Size(), tasks, batches, stats)
		}
	}
	return ctx.Err()
}

func (s *Scanner) processInpx(ctx context.Context, rel, abs string, size int64, tasks chan<- task, batches chan<- batch, stats *Stats) {
	var marks []string
	err := s.st.View(func(tx *bolt.Tx) error {
		node, ok := store.GetCatalogNode(tx, rel)
		if ok && s.cfg.InpxSkip && node.CatType == store.CatInpx && node.Size == size {
			marks = append(marks, rel)
		}
		return nil
	})
	if err != nil {
		stats.BadFiles.Add(1)
		stats.FilesDone.Add(1)
		return
	}
	if len(marks) > 0 {
		sendBatch(ctx, batches, batch{Kind: kindMark, Marks: marks})
		stats.InpxSkipped.Add(1)
		stats.FilesDone.Add(1)
		return
	}

	f, err := inpx.Open(abs)
	if err != nil {
		s.log.Warn("open inpx", "file", abs, "err", err)
		stats.BadFiles.Add(1)
		stats.FilesDone.Add(1)
		return
	}
	entries, err := f.InpEntries()
	f.Close()
	if err != nil {
		s.log.Warn("list inpx entries", "file", abs, "err", err)
		stats.BadFiles.Add(1)
		stats.FilesDone.Add(1)
		return
	}

	var changed []inpx.Entry
	var inpMarks []string
	for _, ent := range entries {
		entryRel := rel + "/" + ent.Name
		stampMatch := false
		err := s.st.View(func(tx *bolt.Tx) error {
			stmp, ok := store.GetStamp(tx, entryRel)
			if ok && s.cfg.InpxSkip && stmp.Size == ent.Size {
				stampMatch = true
			}
			return nil
		})
		if err != nil {
			continue
		}
		if stampMatch {
			inpMarks = append(inpMarks, entryRel)
			stats.InpSkipped.Add(1)
			continue
		}
		changed = append(changed, ent)
	}
	if len(inpMarks) > 0 {
		sendBatch(ctx, batches, batch{Kind: kindMark, Marks: inpMarks})
	}
	if len(changed) == 0 {
		sendBatch(ctx, batches, batch{Kind: kindNode, Imp: &importBatch{InpxRel: rel, InpxSize: size}})
		stats.InpxProcessed.Add(1)
		stats.FilesDone.Add(1)
		return
	}
	stats.InpxProcessed.Add(1)
	select {
	case tasks <- task{InpxRel: rel, InpxAbs: abs, InpxSize: size, Entries: changed}:
	case <-ctx.Done():
	}
}

func (s *Scanner) workerLoop(ctx context.Context, tasks <-chan task, batches chan<- batch, stats *Stats, fail func(error)) {
	var buf []fallbackBook
	var bufCatalog string
	var bufCatType int
	var bufCatalogSize int64
	flushBuf := func() {
		if len(buf) > 0 {
			books := make([]fallbackBook, len(buf))
			copy(books, buf)
			sendBatch(ctx, batches, batch{Kind: kindImportFiles, Catalog: bufCatalog, CatType: bufCatType, CatalogSize: bufCatalogSize, Books: books})
			buf = buf[:0]
		}
	}
	for t := range tasks {
		if ctx.Err() != nil {
			return
		}
		switch t.Kind {
		case taskFile:
			fb := s.processFile(t, stats)
			stats.FilesDone.Add(1)
			if fb == nil {
				continue
			}
			if len(buf) == 0 {
				bufCatalog, bufCatType, bufCatalogSize = t.RelDir, store.CatNormal, int64(0)
			} else if bufCatalog != t.RelDir || bufCatType != store.CatNormal {
				flushBuf()
				bufCatalog, bufCatType, bufCatalogSize = t.RelDir, store.CatNormal, int64(0)
			}
			buf = append(buf, *fb)
			if len(buf) >= batchSize {
				flushBuf()
			}
			continue
		case taskZip:
			flushBuf()
			books := s.processZip(t, stats)
			stats.FilesDone.Add(1)
			if len(books) > 0 {
				sendBatch(ctx, batches, batch{Kind: kindImportFiles, Catalog: t.RelFile, CatType: store.CatZip, CatalogSize: t.Size, Books: books})
			}
			continue
		}
		s.processInpxTask(ctx, t, batches, stats)
		stats.FilesDone.Add(1)
	}
	flushBuf()
}

func (s *Scanner) processInpxTask(ctx context.Context, t task, batches chan<- batch, stats *Stats) {
	start := time.Now()
	workers := s.cfg.ScanWorkers
	if workers > len(t.Entries) {
		workers = len(t.Entries)
	}
	if workers < 1 {
		workers = 1
	}
	chunk := (len(t.Entries) + workers - 1) / workers
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		lo := i * chunk
		if lo >= len(t.Entries) {
			break
		}
		hi := lo + chunk
		if hi > len(t.Entries) {
			hi = len(t.Entries)
		}
		wg.Add(1)
		go func(entries []inpx.Entry) {
			defer wg.Done()
			f, err := inpx.Open(t.InpxAbs)
			if err != nil {
				s.log.Warn("open inpx", "file", t.InpxAbs, "err", err)
				stats.BadFiles.Add(1)
				return
			}
			defer f.Close()
			for _, ent := range entries {
				if ctx.Err() != nil {
					return
				}
				s.processEntry(ctx, f, t, ent, batches, stats)
			}
		}(t.Entries[lo:hi])
	}
	wg.Wait()
	s.log.Info("inpx task done",
		"file", t.InpxRel,
		"entries", len(t.Entries),
		"workers", workers,
		"elapsed", time.Since(start).Round(time.Millisecond).String())
}

func (s *Scanner) processEntry(ctx context.Context, f *inpx.File, t task, ent inpx.Entry, batches chan<- batch, stats *Stats) {
	rc, err := f.OpenEntry(ent.Name)
	if err != nil {
		s.log.Warn("open entry", "file", t.InpxAbs, "entry", ent.Name, "err", err)
		stats.BadFiles.Add(1)
		return
	}
	recs, skipped, err := f.ParseEntryWithSkipped(rc)
	rc.Close()
	if err != nil {
		s.log.Warn("parse entry", "file", t.InpxAbs, "entry", ent.Name, "err", err)
		stats.BadFiles.Add(1)
	}
	if skipped > 0 {
		s.log.Warn("parse entry: skipped overlong lines", "file", t.InpxAbs, "entry", ent.Name, "skipped", skipped)
	}
	entryRel := t.InpxRel + "/" + ent.Name
	var items []importItem
	for _, rec := range recs {
		if inpx.IsDeleted(rec) {
			continue
		}
		folder := f.EntryFolder(ent.Name, rec)
		if s.cfg.InpxTestZip || s.cfg.InpxTestFiles {
			zipPath := filepath.Join(filepath.Dir(t.InpxAbs), folder)
			zi, zerr := os.Stat(zipPath)
			if zerr != nil || zi.IsDir() {
				continue
			}
			if s.cfg.InpxTestFiles {
				name := rec.Get(inpx.FieldFile) + "." + rec.Get(inpx.FieldExt)
				if !fileInZip(zipPath, name) {
					continue
				}
			}
		}
		items = append(items, importItem{Folder: folder, Rec: rec})
	}
	stats.InpProcessed.Add(1)
	for i := 0; i < len(items); i += batchSize {
		end := i + batchSize
		if end > len(items) {
			end = len(items)
		}
		ib := &importBatch{
			InpxRel:    t.InpxRel,
			InpxSize:   t.InpxSize,
			EntryRel:   entryRel,
			EntrySize:  ent.Size,
			EntryMtime: ent.ModTime.Unix(),
			Items:      items[i:end],
			NoStamp:    err != nil,
		}
		if !sendBatch(ctx, batches, batch{Kind: kindImport, Imp: ib}) {
			return
		}
	}
	if len(items) == 0 {
		ib := &importBatch{
			InpxRel:    t.InpxRel,
			InpxSize:   t.InpxSize,
			EntryRel:   entryRel,
			EntrySize:  ent.Size,
			EntryMtime: ent.ModTime.Unix(),
			NoStamp:    err != nil,
		}
		sendBatch(ctx, batches, batch{Kind: kindImport, Imp: ib})
	}
}

func fileInZip(zipPath, name string) bool {
	f, err := os.Open(zipPath)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return false
	}
	for _, e := range zr.File {
		if e.Name == name {
			return true
		}
	}
	return false
}

func sendBatch(ctx context.Context, batches chan<- batch, b batch) bool {
	select {
	case batches <- b:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Scanner) writerLoop(ctx context.Context, batches <-chan batch, scanID int64, stats *Stats) error {
	for b := range batches {
		if ctx.Err() != nil && len(b.Marks) == 0 && b.Imp == nil && len(b.Books) == 0 {
			continue
		}
		err := s.st.Update(func(tx *bolt.Tx) error {
			return s.applyBatch(tx, b, scanID, stats)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) applyBatch(tx *bolt.Tx, b batch, scanID int64, stats *Stats) error {
	switch b.Kind {
	case kindMark:
		for _, m := range b.Marks {
			if err := s.markSubtreeSeen(tx, m, scanID, stats); err != nil {
				return err
			}
		}
	case kindNode:
		if err := s.ensureInpxNode(tx, b.Imp.InpxRel, b.Imp.InpxSize, true); err != nil {
			return err
		}
	case kindImport:
		if err := s.applyImport(tx, b.Imp, scanID, stats); err != nil {
			return err
		}
	case kindMarkBook:
		for _, id := range b.Marks {
			uid, ok := s.st.LookupUID(tx, id)
			if !ok {
				continue
			}
			book, found := store.GetBook(tx, uid)
			if !found {
				if err := s.st.DeleteUID(tx, id); err != nil {
					return err
				}
				stats.StaleHealed.Add(1)
				continue
			}
			book.Seen = scanID
			availChanged := book.Avail != 2
			if availChanged {
				book.Avail = 2
			}
			if err := store.PutBook(tx, book); err != nil {
				return err
			}
			if availChanged {
				if err := search.UpdateBookIndex(tx, book); err != nil {
					return err
				}
			}
			stats.BooksUnchanged.Add(1)
		}
	case kindMarkCatalog:
		for _, p := range b.Marks {
			if err := s.markCatalogBooks(tx, p, scanID, stats); err != nil {
				return err
			}
		}
	case kindImportFiles:
		if err := s.applyFallbackBooks(tx, b, scanID, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) ensureInpxNode(tx *bolt.Tx, rel string, size int64, update bool) error {
	parent := path.Dir(rel)
	if parent == "." || parent == "" {
		parent = "."
	}
	if parent != "." {
		if err := store.EnsureCatalogPath(tx, parent, store.CatNormal, 0, false); err != nil {
			return err
		}
	}
	node := store.CatalogNode{
		Path:    rel,
		Name:    path.Base(rel),
		Parent:  parent,
		CatType: store.CatInpx,
		Size:    size,
	}
	return store.UpsertCatalogNode(tx, node, update)
}

func (s *Scanner) applyImport(tx *bolt.Tx, ib *importBatch, scanID int64, stats *Stats) error {
	// Узел .inp-файла: при ошибке парсинга entry помечаем файл «грязным»
	// (сентинельный размер 0), чтобы файловый пропуск по совпадению размера
	// не проглотил повторную обработку (BUG-73). Здоровые entry-батчи dirty-узел
	// не чинят — чинит его kindNode-батч, посылаемый когда все entry stamped.
	writeNode := true
	nodeSize := ib.InpxSize
	if ib.NoStamp {
		nodeSize = 0
	} else if node, ok := store.GetCatalogNode(tx, ib.InpxRel); ok && node.Size == 0 {
		writeNode = false
	}
	if writeNode {
		if err := s.ensureInpxNode(tx, ib.InpxRel, nodeSize, true); err != nil {
			return err
		}
	}
	entryDir := path.Dir(ib.EntryRel)
	entryName := path.Base(ib.EntryRel)
	if entryDir != "." && entryDir != ib.InpxRel {
		if err := store.EnsureCatalogPath(tx, entryDir, store.CatNormal, 0, false); err != nil {
			return err
		}
	}
	inpNode := store.CatalogNode{
		Path:    ib.EntryRel,
		Name:    entryName,
		Parent:  entryDir,
		CatType: store.CatInpx,
		Size:    ib.EntrySize,
	}
	if err := store.UpsertCatalogNode(tx, inpNode, true); err != nil {
		return err
	}
	if !ib.NoStamp {
		if err := store.PutStamp(tx, ib.EntryRel, store.Stamp{Size: ib.EntrySize, Mtime: ib.EntryMtime}); err != nil {
			return err
		}
	}
	for i := range ib.Items {
		if err := s.applyItem(tx, ib.EntryRel, ib.Items[i], scanID, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) applyItem(tx *bolt.Tx, entryRel string, item importItem, scanID int64, stats *Stats) error {
	zipPath := path.Join(entryRel, item.Folder)
	filename := item.Rec.Get(inpx.FieldFile) + "." + item.Rec.Get(inpx.FieldExt)
	if err := store.EnsureCatalogPath(tx, zipPath, store.CatInp, 0, false); err != nil {
		return err
	}
	identity := zipPath + "/" + filename
	if uid, ok := s.st.LookupUID(tx, identity); ok {
		if book, found := store.GetBook(tx, uid); found {
			book.Seen = scanID
			availChanged := book.Avail != 2
			if availChanged {
				book.Avail = 2
			}
			if err := store.PutBook(tx, book); err != nil {
				return err
			}
			if availChanged {
				if err := search.UpdateBookIndex(tx, book); err != nil {
					return err
				}
			}
			stats.BooksUnchanged.Add(1)
			return nil
		}
		if err := s.st.DeleteUID(tx, identity); err != nil {
			return err
		}
		stats.StaleHealed.Add(1)
	}
	uid, err := s.st.NextUID(tx)
	if err != nil {
		return err
	}
	title := strings.Trim(item.Rec.Get(inpx.FieldTitle), stripSymbols)
	lang := strings.Trim(item.Rec.Get(inpx.FieldLang), stripSymbols)
	if full, ok := s.langs[strings.ToUpper(lang)]; ok {
		lang = full
	}
	docdate := strings.Trim(item.Rec.Get(inpx.FieldDate), stripSymbols)
	serno := parseSerno(item.Rec.Get(inpx.FieldSerNo))
	filesize := parseSize(item.Rec.Get(inpx.FieldSize))
	var authorNames, genreNames []string
	var seriesRefs []store.SeriesRef
	for _, a := range item.Rec.Authors {
		authorNames = append(authorNames, strings.ReplaceAll(a, ",", " "))
	}
	for _, g := range item.Rec.Genres {
		genreNames = append(genreNames, strings.Trim(strings.ToLower(g), stripSymbols))
	}
	for _, se := range item.Rec.Series {
		seriesRefs = append(seriesRefs, store.SeriesRef{Ser: strings.TrimSpace(se), No: serno})
	}
	book := store.Book{
		UID:          uid,
		Filename:     filename,
		Path:         zipPath,
		Catalog:      zipPath,
		Ext:          strings.ToLower(item.Rec.Get(inpx.FieldExt)),
		Title:        title,
		Annotated:    false,
		Docdate:      docdate,
		Lang:         lang,
		LangCode:     langCode(title),
		Filesize:     filesize,
		CatType:      store.CatInp,
		Avail:        2,
		Seen:         scanID,
		Registerdate: store.NowRFC3339(),
		Authors:      authorNames,
		Genres:       genreNames,
		Series:       seriesRefs,
	}
	if err := store.PutBook(tx, book); err != nil {
		return err
	}
	if err := s.st.PutUID(tx, identity, uid); err != nil {
		return err
	}
	uidKeyStr := string(store.UIDKey(uid))
	if err := tx.Bucket([]byte("cat_books")).Put([]byte(zipPath+"\x00"+uidKeyStr), []byte{}); err != nil {
		return err
	}
	for _, a := range item.Rec.Authors {
		name := strings.ReplaceAll(a, ",", " ")
		if err := store.PutAuthor(tx, name, store.AuthorRec{Name: name, LangCode: langCode(name)}); err != nil {
			return err
		}
		if err := tx.Bucket([]byte("author_books")).Put([]byte(name+"\x00"+uidKeyStr), []byte{}); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "A:"+name); err != nil {
			return err
		}
	}
	gb := tx.Bucket([]byte("genres"))
	for _, g := range item.Rec.Genres {
		gn := strings.Trim(strings.ToLower(g), stripSymbols)
		if gb.Get([]byte(gn)) == nil {
			if err := gb.Put([]byte(gn), toJSON(store.GenreRec{Genre: gn, Section: unknownGenre, Subsection: gn})); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("genre_books")).Put([]byte(gn+"\x00"+uidKeyStr), []byte{}); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "G:"+gn); err != nil {
			return err
		}
	}
	for _, se := range item.Rec.Series {
		sn := strings.TrimSpace(se)
		if err := store.PutSeries(tx, sn, store.SeriesRec{Ser: sn, LangCode: langCode(sn)}); err != nil {
			return err
		}
		if err := tx.Bucket([]byte("series_books")).Put([]byte(sn+"\x00"+uidKeyStr), []byte(strconv.Itoa(serno))); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "S:"+sn); err != nil {
			return err
		}
	}
	if err := search.IndexBook(tx, uid, title, docdate, book.Avail); err != nil {
		return err
	}
	stats.BooksAdded.Add(1)
	return nil
}

func (s *Scanner) markSubtreeSeen(tx *bolt.Tx, root string, scanID int64, stats *Stats) error {
	prefix := []byte(root + "/")
	c := tx.Bucket([]byte("catalog")).Cursor()
	for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		var node store.CatalogNode
		if err := json.Unmarshal(v, &node); err != nil {
			continue
		}
		if err := s.markCatalogBooks(tx, node.Path, scanID, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) markCatalogBooks(tx *bolt.Tx, catalogPath string, scanID int64, stats *Stats) error {
	prefix := []byte(catalogPath + "\x00")
	c := tx.Bucket([]byte("cat_books")).Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
		if err != nil {
			continue
		}
		book, ok := store.GetBook(tx, uid)
		if !ok {
			if err := tx.Bucket([]byte("cat_books")).Delete(k); err != nil {
				return err
			}
			stats.StaleHealed.Add(1)
			continue
		}
		book.Seen = scanID
		availChanged := book.Avail != 2
		if availChanged {
			book.Avail = 2
		}
		if err := store.PutBook(tx, book); err != nil {
			return err
		}
		if availChanged {
			if err := search.UpdateBookIndex(tx, book); err != nil {
				return err
			}
		}
		stats.BooksUnchanged.Add(1)
	}
	return nil
}

func (s *Scanner) finalize(scanID int64, stats *Stats) error {
	return s.st.Update(func(tx *bolt.Tx) error {
		bb := tx.Bucket([]byte("books"))
		c := bb.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var b store.Book
			if err := json.Unmarshal(v, &b); err != nil {
				continue
			}
			if b.Seen != scanID && b.Avail != 0 {
				b.Avail = 0
				if err := store.PutBook(tx, b); err != nil {
					return err
				}
				if err := search.UpdateBookIndex(tx, b); err != nil {
					return err
				}
				stats.BooksDeleted.Add(1)
			}
		}
		counters := []struct {
			name   string
			bucket string
		}{
			{"allcatalogs", "catalog"},
			{"allauthors", "authors"},
			{"allgenres", "genres"},
			{"allseries", "series"},
		}
		liveBooks := 0
		bc := bb.Cursor()
		for k, v := bc.First(); k != nil; k, v = bc.Next() {
			var b store.Book
			if err := json.Unmarshal(v, &b); err == nil && b.Avail != 0 {
				liveBooks++
			}
		}
		if err := store.PutCounter(tx, "allbooks", int64(liveBooks)); err != nil {
			return err
		}
		for _, ct := range counters {
			if err := store.PutCounter(tx, ct.name, int64(store.Count(tx, ct.bucket))); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("meta")).Put([]byte("last_scan"), []byte(store.NowRFC3339()))
	})
}

func parseSerno(s string) int {
	s = strings.ReplaceAll(s, " ", "")
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func parseSize(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func toJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func printStats(st *Stats) {
	fmt.Println("***** sopds-scan")
	fmt.Println("Inpx files processed :", st.InpxProcessed.Load())
	fmt.Println("Inpx files skipped   :", st.InpxSkipped.Load())
	fmt.Println("Inp entries processed:", st.InpProcessed.Load())
	fmt.Println("Inp entries skipped  :", st.InpSkipped.Load())
	fmt.Println("Books added          :", st.BooksAdded.Load())
	fmt.Println("Books unchanged      :", st.BooksUnchanged.Load())
	fmt.Println("Books deleted        :", st.BooksDeleted.Load(), "(logical)")
	fmt.Println("Stale healed         :", st.StaleHealed.Load())
	fmt.Println("Archives scanned     :", st.ArchivesScanned.Load())
	fmt.Println("Archives skipped     :", st.ArchivesSkipped.Load())
	fmt.Println("Bad archives         :", st.BadArchives.Load())
	fmt.Println("Bad files            :", st.BadFiles.Load(), "(bad books included)")
	fmt.Println("Ignored files        :", st.IgnoredFiles.Load())
	fmt.Println("Files done / total   :", st.FilesDone.Load(), "/", st.FilesTotal.Load())
	fmt.Println("Time estimated       :", st.Elapsed.Round(time.Millisecond))
}
