package torrent

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

type anacrolixFetcher struct {
	log *slog.Logger
}

func NewAnacrolixFetcher(log *slog.Logger) Fetcher {
	if log == nil {
		log = slog.Default()
	}
	return anacrolixFetcher{log: log}
}

func (f anacrolixFetcher) Fetch(ctx context.Context, req FetchRequest) (*TorrentInfo, error) {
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
	} else {
		return nil, fmt.Errorf("no magnet or torrent path")
	}
	st := newLibStorage(req.StagingDir, req.LibraryRoot, f.log)
	spec.Storage = st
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
			f.log.Warn("torrent: proxy ignored for dht and utp, connecting directly", "error", err)
		} else {
			f.log.Info("torrent: socks5 proxy for dht and utp", "proxy", proxyAddr, "remote_dns", remoteDNS)
			cfg.ListenPacket = func(network, addr string) (net.PacketConn, error) {
				return newSocksUDPConn(ctx, proxyAddr, auth, remoteDNS)
			}
		}
	}
	client, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("torrent client: %w", err)
	}
	defer client.Close()
	t, _, err := client.AddTorrentSpec(spec)
	if err != nil {
		return nil, fmt.Errorf("add torrent: %w", err)
	}
	select {
	case <-t.GotInfo():
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	info := t.Info()
	if info == nil {
		return nil, fmt.Errorf("torrent metadata unavailable")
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
		f.log.Info("torrent: library already in sync", "infohash", meta.InfoHash, "pieces", meta.PieceCount)
		return meta, nil
	}
	f.log.Info("torrent: delta download", "infohash", meta.InfoHash,
		"changed_files", len(vr.Changed), "missing_bytes", vr.MissingBytes)
	st.SetHave(vr.Have)
	if err := t.OpenStorage(ctx, nil); err != nil {
		return nil, fmt.Errorf("torrent: open storage: %w", err)
	}
	tfs := t.Files()
	layouts := buildLayouts(meta.Files, topDir(meta))
	order := changedOrder(layouts, vr.Changed)
	piecesDir := filepath.Join(req.StagingDir, meta.InfoHash, "pieces")
	placeOne := func(oi int) error {
		l := layouts[oi]
		dst := filepath.Join(req.LibraryRoot, l.Rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".torrent-tmp"
		if err := assembleFile(piecesDir, layouts, req.LibraryRoot, meta, l, tmp); err != nil {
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
			if err := placeOne(oi); err != nil {
				return nil, err
			}
			f.log.Info("torrent: placed file", "path", layouts[oi].Rel,
				"progress", fmt.Sprintf("%d/%d", done+1, len(order)))
			done++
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
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
	meta.Placed = true
	return meta, nil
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
