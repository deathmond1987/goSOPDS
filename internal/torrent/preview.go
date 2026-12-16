package torrent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// PreviewInfo — метаданные раздачи, полученные без закачки контента.
type PreviewInfo struct {
	Name      string   `json:"name"`
	Size      int64    `json:"size"`
	FileCount int      `json:"file_count"`
	Files     []string `json:"files"`
}

// PreviewMeta получает метаданные раздачи по magnet-ссылке, не скачивая контент:
// одноразовый клиент с null-хранилищем ждёт метаданные от DHT/пиров
// (ut_metadata) до отмены ctx. Прокси, как у fetcher.go, покрывает только
// DHT/uTP (ListenPacket), TCP до пиров идёт напрямую.
func PreviewMeta(ctx context.Context, magnet, proxy string, log *slog.Logger) (*PreviewInfo, error) {
	if log == nil {
		log = slog.Default()
	}
	spec, err := torrent.TorrentSpecFromMagnetUri(strings.TrimSpace(magnet))
	if err != nil {
		return nil, fmt.Errorf("parse magnet: %w", err)
	}
	spec.Storage = nullStorage{}
	spec.DisableInitialPieceCheck = true
	cfg := torrent.NewDefaultClientConfig()
	cfg.NoUpload = true
	cfg.NoDHT = false
	cfg.Seed = false
	if p := strings.TrimSpace(proxy); p != "" {
		proxyAddr, auth, remoteDNS, err := parseSocks5ProxyURL(p)
		if err != nil {
			log.Warn("torrent preview: proxy ignored, connecting directly", "error", err)
		} else {
			cfg.ListenPacket = func(network, addr string) (net.PacketConn, error) {
				return newSocksUDPConn(ctx, proxyAddr, auth, remoteDNS, log)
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
		return nil, fmt.Errorf("torrent preview: %w", ctx.Err())
	}
	info := t.Info()
	if info == nil {
		return nil, fmt.Errorf("torrent metadata unavailable")
	}
	return previewInfoFrom(info), nil
}

// previewInfoFrom собирает PreviewInfo из metainfo.Info; пути файлов остаются
// сырыми (не очищаются), чтобы вызывающий мог проверить сегменты на `..` и
// абсолютные пути до Join.
func previewInfoFrom(info *metainfo.Info) *PreviewInfo {
	p := &PreviewInfo{Name: info.Name, Size: info.TotalLength()}
	if len(info.Files) == 0 {
		if info.Length > 0 {
			p.FileCount = 1
			p.Files = []string{info.Name}
		}
		return p
	}
	p.FileCount = len(info.Files)
	p.Files = make([]string, 0, len(info.Files))
	for _, fl := range info.Files {
		p.Files = append(p.Files, strings.Join(fl.Path, "/"))
	}
	return p
}

var errNullStorage = errors.New("null storage: no data")

// nullStorage — хранилище-заглушка для metadata-only превью: ничего не пишет
// на диск и не читает; контент не закачивается (DownloadAll не вызывается).
type nullStorage struct{}

func (nullStorage) OpenTorrent(ctx context.Context, info *metainfo.Info, infoHash metainfo.Hash) (storage.TorrentImpl, error) {
	capFunc := func() (int64, bool) { return 0, false }
	return storage.TorrentImpl{
		Piece:    func(p metainfo.Piece) storage.PieceImpl { return nullPiece{} },
		Close:    func() error { return nil },
		Capacity: &capFunc,
	}, nil
}

type nullPiece struct{}

func (nullPiece) ReadAt(p []byte, off int64) (int, error)  { return 0, errNullStorage }
func (nullPiece) WriteAt(p []byte, off int64) (int, error) { return 0, errNullStorage }
func (nullPiece) MarkComplete() error                      { return errNullStorage }
func (nullPiece) MarkNotComplete() error                   { return errNullStorage }
func (nullPiece) Completion() storage.Completion {
	return storage.Completion{Ok: true, Complete: false}
}
