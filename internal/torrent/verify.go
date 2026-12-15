package torrent

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

type verifyResult struct {
	Have         []bool
	Changed      []string
	MissingBytes int64
}

func verifyLibrary(ctx context.Context, meta *TorrentInfo, pieceHashes []byte, pieceLen int64,
	root string, cache *PieceCache, log *slog.Logger, progress func(done, total int64),
) (*verifyResult, error) {
	if pieceLen <= 0 || len(pieceHashes) == 0 {
		return nil, errors.New("verify: torrent has no piece hashes")
	}
	if len(meta.Files) == 0 {
		return nil, errors.New("verify: torrent has no files")
	}
	layouts := buildLayouts(meta.Files, topDir(meta))
	total := meta.TotalSize
	numPieces := len(pieceHashes) / 20
	have := make([]bool, numPieces)
	res := &verifyResult{Have: have}

	needHash := make([]bool, len(layouts))
	stamps := make([]fileStamp, len(layouts))
	for i := range layouts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l := &layouts[i]
		st, err := os.Stat(filepath.Join(root, l.Rel))
		if err != nil {
			needHash[i] = true
			continue
		}
		stamps[i] = fileStamp{Size: st.Size(), Mtime: st.ModTime().UnixNano()}
		if cache != nil {
			if c, ok := cache.Get(l.Rel); ok && c.Ok && c.Size == stamps[i].Size && c.Mtime == stamps[i].Mtime {
				markRange(have, l, pieceLen, true)
				needHash[i] = false
				continue
			}
		}
		needHash[i] = true
	}

	var hashList []int
	inList := make([]bool, numPieces)
	for i := range layouts {
		if !needHash[i] || layouts[i].Length <= 0 {
			continue
		}
		l := &layouts[i]
		p0 := l.Off / pieceLen
		p1 := (l.Off + l.Length - 1) / pieceLen
		for p := p0; p <= p1 && p < int64(numPieces); p++ {
			if !inList[p] {
				inList[p] = true
				hashList = append(hashList, int(p))
			}
		}
	}

	if len(hashList) > 0 {
		if log != nil {
			log.Info("torrent: verify: hashing pieces", "pieces", len(hashList))
		}
		workers := runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
		if workers > len(hashList) {
			workers = len(hashList)
		}
		chunk := (len(hashList) + workers - 1) / workers
		var wg sync.WaitGroup
		var donePieces atomic.Int64
		totalPieces := int64(len(hashList))
		for w := 0; w < workers; w++ {
			lo := w * chunk
			if lo >= len(hashList) {
				break
			}
			hi := min(lo+chunk, len(hashList))
			wg.Add(1)
			go func(list []int) {
				defer wg.Done()
				fc := newFileCache(root, 8)
				defer fc.closeAll()
				scratch := make([]byte, pieceLen)
				for _, p := range list {
					if ctx.Err() != nil {
						return
					}
					have[p] = hashPiece(fc, layouts, pieceHashes, p, pieceLen, total, scratch)
					if progress != nil {
						if done := donePieces.Add(1); done%64 == 0 || done == totalPieces {
							progress(done, totalPieces)
						}
					}
				}
			}(hashList[lo:hi])
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	for i := range layouts {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		l := &layouts[i]
		if !needHash[i] {
			continue
		}
		allOK := true
		if l.Length > 0 {
			p0 := l.Off / pieceLen
			p1 := (l.Off + l.Length - 1) / pieceLen
			for p := p0; p <= p1 && p < int64(numPieces); p++ {
				if !have[p] {
					allOK = false
				}
			}
		}
		if allOK && stamps[i].Mtime != 0 && cache != nil {
			cache.Put(l.Rel, fileStamp{Size: stamps[i].Size, Mtime: stamps[i].Mtime, Ok: true})
		}
		if !allOK {
			res.Changed = append(res.Changed, l.Rel)
		}
	}
	for p := 0; p < numPieces; p++ {
		if have[p] || int64(p)*pieceLen >= total {
			continue
		}
		res.MissingBytes += pieceLenFor(total, pieceLen, p)
	}
	if log != nil {
		log.Info("torrent: verify done", "files", len(layouts), "changed", len(res.Changed),
			"missing_bytes", res.MissingBytes)
	}
	return res, nil
}

func markRange(have []bool, l *fileLayout, pieceLen int64, val bool) {
	if l.Length <= 0 {
		return
	}
	p0 := l.Off / pieceLen
	p1 := (l.Off + l.Length - 1) / pieceLen
	for p := p0; p <= p1 && p < int64(len(have)); p++ {
		have[p] = val
	}
}

type fileCache struct {
	mu    sync.Mutex
	root  string
	cap   int
	files map[string]*os.File
}

func newFileCache(root string, cap int) *fileCache {
	return &fileCache{root: root, cap: cap, files: map[string]*os.File{}}
}

func (fc *fileCache) get(rel string) (*os.File, error) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if f, ok := fc.files[rel]; ok {
		return f, nil
	}
	f, err := os.Open(filepath.Join(fc.root, rel))
	if err != nil {
		return nil, err
	}
	if len(fc.files) >= fc.cap {
		for k, v := range fc.files {
			v.Close()
			delete(fc.files, k)
		}
	}
	fc.files[rel] = f
	return f, nil
}

func (fc *fileCache) closeAll() {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	for k, v := range fc.files {
		v.Close()
		delete(fc.files, k)
	}
}

func hashPiece(fc *fileCache, layouts []fileLayout, pieceHashes []byte, idx int, pieceLen, total int64, scratch []byte) bool {
	if idx*20+20 > len(pieceHashes) {
		return false
	}
	segs := pieceSegs(layouts, total, pieceLen, idx)
	if len(segs) == 0 {
		return false
	}
	h := sha1.New()
	for _, s := range segs {
		f, err := fc.get(layouts[s.File].Rel)
		if err != nil {
			return false
		}
		if int64(len(scratch)) < s.N {
			return false
		}
		n, rerr := f.ReadAt(scratch[:s.N], s.SrcOff)
		if n != int(s.N) || (rerr != nil && rerr != io.EOF) {
			return false
		}
		h.Write(scratch[:s.N])
	}
	return bytes.Equal(h.Sum(nil), pieceHashes[idx*20:idx*20+20])
}
