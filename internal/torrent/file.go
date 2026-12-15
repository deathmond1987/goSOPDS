package torrent

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path"
)

type TorrentFile struct {
	Path string
	Size int64
}

type TorrentInfo struct {
	Name        string
	InfoHash    string
	Announce    string
	PieceLength int64
	PieceCount  int
	PieceHashes []byte
	TotalSize   int64
	Files       []TorrentFile
	Changed     []string
	Placed      bool
	// FreshPieces отмечает пьесы, хэш которых доказан в текущей сессии (скачаны
	// с проверкой или перепроверены на складе). Длина равна PieceCount; пустое
	// значение означает «ничего не доказано» — тогда проверка после раскладки
	// хэширует всё как прежде.
	FreshPieces []bool
}

func ParseTorrent(data []byte) (*TorrentInfo, error) {
	v, err := bdecode(data)
	if err != nil {
		return nil, err
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("torrent: root is not a dict")
	}
	info, ok := root["info"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("torrent: no info dict")
	}
	h := sha1.Sum(bencode(info))
	out := &TorrentInfo{InfoHash: hex.EncodeToString(h[:])}
	if a, ok := root["announce"].(string); ok {
		out.Announce = a
	}
	name, _ := info["name"].(string)
	out.Name = name
	pl, _ := info["piece length"].(int64)
	if pl <= 0 {
		return nil, fmt.Errorf("torrent: info.piece length missing or invalid")
	}
	out.PieceLength = pl
	pieces, _ := info["pieces"].(string)
	if len(pieces) == 0 || len(pieces)%20 != 0 {
		return nil, fmt.Errorf("torrent: info.pieces length invalid")
	}
	out.PieceCount = len(pieces) / 20
	if files, ok := info["files"].([]any); ok {
		for _, f := range files {
			fm, ok := f.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("torrent: malformed files entry")
			}
			parts, _ := fm["path"].([]any)
			seg := make([]string, 0, len(parts))
			for _, p := range parts {
				s, _ := p.(string)
				seg = append(seg, s)
			}
			size, _ := fm["length"].(int64)
			out.Files = append(out.Files, TorrentFile{Path: path.Join(seg...), Size: size})
			out.TotalSize += size
		}
	} else {
		size, _ := info["length"].(int64)
		out.Files = []TorrentFile{{Path: name, Size: size}}
		out.TotalSize = size
	}
	return out, nil
}
