package torrent

import (
	"context"
	"fmt"
	"log/slog"
	"net"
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
	t.DownloadAll()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		completed := t.BytesCompleted()
		total := t.Length()
		if req.Progress != nil {
			req.Progress(completed, total, len(t.KnownSwarm()))
		}
		if total > 0 && completed >= total {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
	return meta, nil
}
