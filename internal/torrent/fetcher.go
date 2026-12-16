package torrent

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

type anacrolixFetcher struct {
	log *slog.Logger

	mu    sync.Mutex
	sess  *clientSession
	drop  bool
	inUse bool
}

func NewAnacrolixFetcher(log *slog.Logger) *anacrolixFetcher {
	if log == nil {
		log = slog.Default()
	}
	return &anacrolixFetcher{log: log}
}

// clientSession держит один torrent-клиент между циклами синхронизации. Таблица
// маршрутизации DHT, установленные соединения и уже полученные метаданные магнита
// живут в этом клиенте: если убивать его на каждом цикле, поиск пиров начинается
// заново и магнит снова несколько минут не может отдать метаданные.
//
// В кэш попадает только сессия, в которой ничего не было разложено по библиотеке.
// Разложенные файлы освобождают свои куски из staging, а клиент продолжает считать
// их загруженными — при повторном использовании такая сессия могла бы навечно
// ждать кусок, которого уже нет ни в кэше, ни в библиотеке.
type clientSession struct {
	key    string
	ctx    context.Context
	stop   context.CancelFunc
	client *torrent.Client
	tr     *torrent.Torrent
	store  *libStorage

	openedMu sync.Mutex
	opened   bool
}

// openStorage открывает хранилище ровно один раз на сессию: повторный
// OpenStorage библиотека отклоняет как «storage already opened», а на
// переиспользованной сессии он уже открыт.
func (s *clientSession) openStorage(ctx context.Context) error {
	s.openedMu.Lock()
	defer s.openedMu.Unlock()
	if s.opened {
		return nil
	}
	if err := s.tr.OpenStorage(ctx, nil); err != nil {
		return err
	}
	s.opened = true
	return nil
}

func (s *clientSession) close() {
	if s == nil {
		return
	}
	s.stop()
	s.client.Close()
}

// Close освобождает клиент из кэша. Когда синхронизация уже идёт, помечается
// только флаг — закрытие выполнит сам Fetch на выходе, чтобы не закрыть клиент
// под идущей закачкой.
func (f *anacrolixFetcher) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inUse {
		f.drop = true
		return
	}
	s := f.sess
	f.sess = nil
	s.close()
}

// claim забирает клиент из кэша, если он тот же (тот же раздачи и те же пути);
// чужой закрывается здесь же, иначе создаётся новый.
func (f *anacrolixFetcher) claim(key string, spec *torrent.TorrentSpec, req FetchRequest) (*clientSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sess != nil && f.sess.key == key {
		s := f.sess
		f.sess = nil
		f.inUse = true
		return s, nil
	}
	old := f.sess
	f.sess = nil
	old.close()
	sess, err := f.open(key, spec, req)
	if err != nil {
		return nil, err
	}
	f.inUse = true
	return sess, nil
}

// release возвращает сессию в кэш (или закрывает её, если переиспользовать нельзя).
func (f *anacrolixFetcher) release(s *clientSession, reusable bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inUse = false
	if f.drop || !reusable {
		f.drop = false
		s.close()
		return
	}
	if f.sess == nil {
		f.sess = s
	}
}

func (f *anacrolixFetcher) open(key string, spec *torrent.TorrentSpec, req FetchRequest) (*clientSession, error) {
	sctx, cancel := context.WithCancel(context.Background())
	store := newLibStorage(req.StagingDir, req.LibraryRoot, f.log)
	spec.Storage = store
	spec.DeferStorageOpen = true
	spec.DisableInitialPieceCheck = true
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = req.StagingDir
	cfg.NoUpload = true
	cfg.NoDHT = false
	cfg.Seed = false
	// Прокси намеренно покрывает только DHT/uTP (ListenPacket), а TCP до пиров идёт напрямую:
	// DHT-трекеры блокируются, доступ до пользователей — нет, поэтому swarm через прокси не
	// гоняется и нагрузка на прокси снимается. GOSOPDS_PROXY при этом глобальная: booktracker
	// использует её целиком, торренты — только в заблокированной части.
	if p := strings.TrimSpace(req.Proxy); p != "" {
		proxyAddr, auth, remoteDNS, err := parseSocks5ProxyURL(p)
		if err != nil {
			f.log.Warn("proxy ignored for dht and utp, connecting directly", "error", err)
		} else {
			f.log.Info("socks5 proxy for dht and utp", "proxy", proxyAddr, "remote_dns", remoteDNS)
			cfg.ListenPacket = func(network, addr string) (net.PacketConn, error) {
				return newSocksUDPConn(sctx, proxyAddr, auth, remoteDNS, f.log)
			}
		}
	}
	client, err := torrent.NewClient(cfg)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("torrent client: %w", err)
	}
	tr, _, err := client.AddTorrentSpec(spec)
	if err != nil {
		client.Close()
		cancel()
		return nil, fmt.Errorf("add torrent: %w", err)
	}
	return &clientSession{key: key, ctx: sctx, stop: cancel, client: client, tr: tr, store: store}, nil
}

// sessionKey идентифицирует раздачу вместе с путями: смена магнита, каталога
// дельта-загрузки или корня библиотеки означает, что клиент надо пересоздать.
func sessionKey(spec *torrent.TorrentSpec, req FetchRequest) string {
	return spec.InfoHash.HexString() + "|" + req.StagingDir + "|" + req.LibraryRoot
}

// metaWaitLogEvery — как часто писать в лог, пока метаданные раздачи не
// получены: без этой строки тихое ожидание пиров неотличимо от висяка.
const metaWaitLogEvery = time.Minute

// awaitInfo ждёт метаданные раздачи. До их получения сверять библиотеку и
// качать нечего, поэтому раз в минуту пишется, сколько пиров найдено и сколько
// уже ждём.
func (f *anacrolixFetcher) awaitInfo(ctx context.Context, t *torrent.Torrent, onPeers func(int)) error {
	start := time.Now()
	tick := time.NewTicker(metaWaitLogEvery)
	defer tick.Stop()
	for {
		select {
		case <-t.GotInfo():
			f.log.Info("metadata received", "peers", t.Stats().TotalPeers,
				"elapsed", time.Since(start).Round(time.Second))
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			st := t.Stats()
			f.log.Info("waiting for metadata", "peers", st.TotalPeers,
				"pending", st.PendingPeers, "elapsed", time.Since(start).Round(time.Second))
			if onPeers != nil {
				onPeers(st.TotalPeers)
			}
		}
	}
}

// saveMetainfo кладёт полученный .torrent на диск: в следующий раз магнит не
// придётся выменивать у пиров заново, сверка начнётся сразу. Трекеры берутся из
// списка, который уже есть у клиента, поэтому сохранённый файл их не теряет.
func (f *anacrolixFetcher) saveMetainfo(dir string, t *torrent.Torrent) {
	if dir == "" {
		return
	}
	mi := t.Metainfo()
	if len(mi.InfoBytes) == 0 {
		return
	}
	name := filepath.Join(dir, t.InfoHash().HexString()+".torrent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.log.Warn("cannot save metainfo", "error", err)
		return
	}
	tmp := name + ".tmp"
	fh, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		f.log.Warn("cannot save metainfo", "error", err)
		return
	}
	werr := mi.Write(fh)
	cerr := fh.Close()
	if werr != nil {
		os.Remove(tmp)
		f.log.Warn("cannot save metainfo", "error", werr)
		return
	}
	if cerr != nil {
		os.Remove(tmp)
		f.log.Warn("cannot save metainfo", "error", cerr)
		return
	}
	if err := os.Rename(tmp, name); err != nil {
		os.Remove(tmp)
		f.log.Warn("cannot save metainfo", "error", err)
		return
	}
	f.log.Info("metainfo saved", "path", name)
}

// loadMetainfo достаёт сохранённый .torrent раздачи. Файл лежит под именем
// infohash магнита, но хэш всё равно сверяется: чужой или побитый файл не
// должен уводить закачку не туда.
func loadMetainfo(dir, infoHash string) (*metainfo.MetaInfo, bool) {
	if dir == "" || infoHash == "" {
		return nil, false
	}
	mi, err := metainfo.LoadFromFile(filepath.Join(dir, infoHash+".torrent"))
	if err != nil {
		return nil, false
	}
	if mi.HashInfoBytes().HexString() != infoHash {
		return nil, false
	}
	return mi, true
}

func (f *anacrolixFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
	var spec *torrent.TorrentSpec
	if req.TorrentPath != "" {
		mi, err := metainfo.LoadFromFile(req.TorrentPath)
		if err != nil {
			return nil, fmt.Errorf("load torrent file: %w", err)
		}
		spec, err = torrent.TorrentSpecFromMetaInfoErr(mi)
		if err != nil {
			return nil, fmt.Errorf("torrent spec: %w", err)
		}
	} else if req.Magnet != "" {
		s, err := torrent.TorrentSpecFromMagnetUri(req.Magnet)
		if err != nil {
			return nil, fmt.Errorf("parse magnet: %w", err)
		}
		spec = s
		if mi, ok := loadMetainfo(req.MetaDir, s.InfoHash.HexString()); ok {
			cs, err := torrent.TorrentSpecFromMetaInfoErr(mi)
			if err != nil {
				f.log.Warn("saved metainfo ignored, using magnet", "error", err)
			} else {
				spec = cs
				f.log.Info("reusing saved metainfo", "infohash", s.InfoHash.HexString())
			}
		}
	} else {
		return nil, fmt.Errorf("no magnet or torrent path")
	}
	key := sessionKey(spec, req)
	sess, err := f.claim(key, spec, req)
	if err != nil {
		return nil, err
	}
	placed := false
	defer func() { f.release(sess, !placed) }()
	st := sess.store
	t := sess.tr
	if err := f.awaitInfo(ctx, t, req.WaitPeers); err != nil {
		return nil, err
	}
	info := t.Info()
	if info == nil {
		return nil, fmt.Errorf("torrent metadata unavailable")
	}
	f.saveMetainfo(req.MetaDir, t)
	if req.MetaReady != nil {
		req.MetaReady()
	}
	if len(info.Pieces) == 0 {
		return nil, fmt.Errorf("torrent: only v1 torrents are supported")
	}
	meta := &TorrentInfo{
		Name:        info.Name,
		InfoHash:    t.InfoHash().HexString(),
		PieceLength: info.PieceLength,
		PieceCount:  len(info.Pieces) / 20,
		PieceHashes: info.Pieces,
	}
	for _, fl := range t.Files() {
		meta.Files = append(meta.Files, TorrentFile{Path: fl.Path(), Size: fl.Length()})
		meta.TotalSize += fl.Length()
	}
	var vp func(done, total int64)
	if req.VerifyProgress != nil {
		pieceLen := meta.PieceLength
		vp = func(done, total int64) { req.VerifyProgress(done*pieceLen, total*pieceLen) }
	}
	vr, err := verifyLibrary(ctx, meta, info.Pieces, info.PieceLength, req.LibraryRoot, req.Cache, f.log, vp)
	if err != nil {
		return nil, err
	}
	meta.Changed = vr.Changed
	if len(vr.Changed) == 0 {
		f.log.Info("library already in sync", "infohash", meta.InfoHash, "pieces", meta.PieceCount)
		return meta, nil
	}
	f.log.Info("delta download", "infohash", meta.InfoHash,
		"changed_files", len(vr.Changed), "missing_bytes", vr.MissingBytes)
	st.SetHave(vr.Have)
	layouts := buildLayouts(meta.Files, topDir(meta))
	order := changedOrder(layouts, vr.Changed)
	// Склад верит только размеру файла, поэтому куски, унаследованные от прошлых
	// запусков, хэшируются до раскладки: битые уводятся в .bad и докачиваются
	// заново, исправные помечаются доказанными. Сделать это нужно до openStorage:
	// клиент один раз считывает Completion() всех пьес при открытии хранилища и
	// дальше запрашивает только законченные, а снятые с хранения пьесы обязаны
	// исчезнуть из склада заранее.
	st.ScanStore(req.StagingDir, meta.InfoHash, meta.PieceLength, meta.TotalSize)
	if err := f.precheckStaged(ctx, st, meta, layouts, order); err != nil {
		return nil, err
	}
	if err := sess.openStorage(ctx); err != nil {
		return nil, fmt.Errorf("torrent: open storage: %w", err)
	}
	tfs := t.Files()
	piecesDir := filepath.Join(req.StagingDir, meta.InfoHash, "pieces")
	a := newAssembler(piecesDir, layouts, req.LibraryRoot, meta, f.log)
	placeOne := func(oi int) error {
		l := layouts[oi]
		dst := filepath.Join(req.LibraryRoot, l.Rel)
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
		return nil
	}
	needed := make(map[int]bool)
	markNeeded := func(idxs []int) {
		clear(needed)
		for _, oi := range idxs {
			p0, p1 := pieceRangeFor(meta.PieceLength, &layouts[oi])
			for p := p0; p < p1; p++ {
				needed[p] = true
			}
		}
	}
	for _, fl := range tfs {
		fl.SetPriority(torrent.PiecePriorityNone)
	}
	markNeeded(order)
	st.FreeUnneeded(needed)
	if len(order) > 0 {
		tfs[order[0]].SetPriority(torrent.PiecePriorityHigh)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	done := 0
	for {
		for done < len(order) {
			oi := order[done]
			p0, p1 := pieceRangeFor(meta.PieceLength, &layouts[oi])
			if !st.PiecesReady(p0, p1) {
				break
			}
			tfs[oi].SetPriority(torrent.PiecePriorityNone)
			before := a.fallbacks
			if err := placeOne(oi); err != nil {
				return nil, err
			}
			args := []any{"path", layouts[oi].Rel, "progress", fmt.Sprintf("%d/%d", done+1, len(order))}
			if n := a.fallbacks - before; n > 0 {
				args = append(args, "from_library", n)
			}
			f.log.Info("placed file", args...)
			done++
			placed = true
			markNeeded(order[done:])
			st.FreeUnneeded(needed)
			if done < len(order) {
				tfs[order[done]].SetPriority(torrent.PiecePriorityHigh)
			}
		}
		if done >= len(order) {
			break
		}
		if req.Progress != nil {
			req.Progress(t.BytesCompleted(), t.Length(), len(t.KnownSwarm()))
		}
		select {
		case <-ctx.Done():
			quiesce(tfs)
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
	// Какие пьесы доказаны в этой сессии — для проверки после раскладки:
	// пересчитывать хэш заново то, что уже сверялось, не нужно.
	meta.FreshPieces = st.FreshSet(meta.PieceCount)
	meta.Placed = true
	return meta, nil
}

// precheckStaged хэширует складские куски изменённых файлов, хэш которых в этой
// сессии не доказан. Битые уводятся в .bad и скачиваются заново, исправные
// помечаются доказанными — тогда проверка после раскладки их не пересчитывает.
func (f *anacrolixFetcher) precheckStaged(ctx context.Context, st *libStorage, meta *TorrentInfo, layouts []fileLayout, order []int) error {
	seen := make(map[int]bool)
	var candidates []int
	for _, oi := range order {
		p0, p1 := pieceRangeFor(meta.PieceLength, &layouts[oi])
		for p := p0; p < p1; p++ {
			if !seen[p] {
				seen[p] = true
				candidates = append(candidates, p)
			}
		}
	}
	stale, err := checkStalePieces(ctx, st, meta, st.UnprovenPieces(candidates))
	if err != nil {
		return err
	}
	if stale > 0 {
		f.log.Warn("staged pieces did not match the torrent, downloading again", "count", stale)
	}
	return nil
}

// quiesce снимает приоритеты со всех файлов, чтобы отменённая закачка не
// продолжала тянуть данные в фоне до следующего цикла.
func quiesce(tfs []*torrent.File) {
	for _, fl := range tfs {
		fl.SetPriority(torrent.PiecePriorityNone)
	}
}

func changedOrder(layouts []fileLayout, changed []string) []int {
	set := make(map[string]bool, len(changed))
	for _, rel := range changed {
		set[rel] = true
	}
	var order []int
	for i := range layouts {
		l := &layouts[i]
		if l.Length > 0 && set[l.Rel] {
			order = append(order, i)
		}
	}
	return order
}

func pieceRangeFor(pieceLen int64, l *fileLayout) (int, int) {
	if pieceLen <= 0 || l.Length <= 0 {
		return 0, 0
	}
	return int(l.Off / pieceLen), int((l.Off+l.Length-1)/pieceLen) + 1
}
