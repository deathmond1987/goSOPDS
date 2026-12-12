package torrent

import (
	"fmt"
	"path/filepath"
	"strconv"
)

type fileLayout struct {
	Rel    string
	TPath  string
	Off    int64
	Length int64
}

type pieceSeg struct {
	File   int
	SrcOff int64
	DstOff int64
	N      int64
}

func buildLayouts(files []TorrentFile, top string) []fileLayout {
	out := make([]fileLayout, 0, len(files))
	var off int64
	for _, f := range files {
		out = append(out, fileLayout{Rel: stripTop(top, f.Path), TPath: f.Path, Off: off, Length: f.Size})
		off += f.Size
	}
	return out
}

func pieceSegs(layouts []fileLayout, total, pieceLen int64, idx int) []pieceSeg {
	if pieceLen <= 0 || idx < 0 {
		return nil
	}
	start := int64(idx) * pieceLen
	if start >= total {
		return nil
	}
	end := start + pieceLen
	if end > total {
		end = total
	}
	var segs []pieceSeg
	for i := range layouts {
		l := &layouts[i]
		if l.Length <= 0 {
			continue
		}
		ovS, ovE := start, l.Off+l.Length
		if ovS < l.Off {
			ovS = l.Off
		}
		if ovE > end {
			ovE = end
		}
		if ovS >= ovE {
			continue
		}
		segs = append(segs, pieceSeg{File: i, SrcOff: ovS - l.Off, DstOff: ovS - start, N: ovE - ovS})
	}
	return segs
}

func pieceLenFor(total, pieceLen int64, idx int) int64 {
	pLen := pieceLen
	if rem := total - int64(idx)*pieceLen; rem < pLen {
		pLen = rem
	}
	return pLen
}

func storeFilePath(piecesDir string, idx int) string {
	return filepath.Join(piecesDir, fmt.Sprintf("%03d", idx%256), strconv.Itoa(idx))
}
