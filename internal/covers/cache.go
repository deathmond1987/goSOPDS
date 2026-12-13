package covers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type mark struct {
	State  string `json:"state"`
	Mime   string `json:"mime"`
	Access int64  `json:"access"`
	Jpg    int64  `json:"jpg"`
	Orig   int64  `json:"orig"`
}

type result struct {
	Thumb    []byte
	Orig     []byte
	OrigMime string
	NoCover  bool
}

type Cache struct {
	st    *store.Store
	cfg   config.Config
	limit int64
	sem   chan struct{}
	mu    sync.Mutex
}

func NewCache(st *store.Store, cfg config.Config) *Cache {
	conc := cfg.CoverExtractConc
	if conc <= 0 {
		conc = 3
	}
	cacheMB := cfg.CoverCacheMB
	if cacheMB <= 0 {
		cacheMB = 512
	}
	return &Cache{
		st:    st,
		cfg:   cfg,
		limit: int64(cacheMB) << 20,
		sem:   make(chan struct{}, conc),
	}
}

func markKey(uid uint64, stamp string) string {
	return strconv.FormatUint(uid, 10) + "/" + stamp
}

func (c *Cache) shardDir(uid uint64) string {
	return filepath.Join(c.cfg.CacheDir(), fmt.Sprintf("%02x", uid&0xFF))
}

func (c *Cache) filePaths(uid uint64, stamp string) (string, string) {
	base := fmt.Sprintf("%d-%s", uid, stamp)
	dir := c.shardDir(uid)
	return filepath.Join(dir, base+".jpg"), filepath.Join(dir, base+".orig")
}

func marshalMark(m mark) []byte {
	b, _ := json.Marshal(m)
	return b
}

func (c *Cache) getMark(uid uint64, stamp string) (mark, bool) {
	var m mark
	found := false
	c.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		v := b.Get([]byte(markKey(uid, stamp)))
		if v == nil {
			return nil
		}
		if json.Unmarshal(v, &m) != nil {
			return nil
		}
		found = true
		return nil
	})
	return m, found
}

func (c *Cache) putMark(uid uint64, stamp string, m mark) {
	key := []byte(markKey(uid, stamp))
	val := marshalMark(m)
	c.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			var err error
			b, err = tx.CreateBucketIfNotExists([]byte("covers"))
			if err != nil {
				return err
			}
		}
		return b.Put(key, val)
	})
}

type latestRec struct {
	Stamp    string `json:"stamp"`
	Path     string `json:"path"`
	Filename string `json:"filename"`
}

func latestKey(uid uint64) []byte {
	return []byte("latest/" + strconv.FormatUint(uid, 10))
}

func (c *Cache) getLatest(uid uint64) (latestRec, bool) {
	var rec latestRec
	found := false
	c.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		v := b.Get(latestKey(uid))
		if v == nil {
			return nil
		}
		if json.Unmarshal(v, &rec) != nil {
			return nil
		}
		found = true
		return nil
	})
	return rec, found
}

func (c *Cache) putLatest(uid uint64, stamp string, book store.Book) {
	rec := latestRec{Stamp: stamp, Path: book.Path, Filename: book.Filename}
	val, _ := json.Marshal(rec)
	c.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		return b.Put(latestKey(uid), val)
	})
}

func ResolveSource(b store.Book, root string) (plainPath, archivePath, entryName string) {
	switch b.CatType {
	case store.CatInp:
		parts := strings.Split(b.Path, "/")
		physRel := b.Path
		if len(parts) >= 3 {
			dir := parts[:len(parts)-3]
			if len(dir) == 0 {
				physRel = parts[len(parts)-1]
			} else {
				physRel = strings.Join(dir, "/") + "/" + parts[len(parts)-1]
			}
		}
		return "", filepath.Join(root, physRel), b.Filename
	case store.CatZip:
		return "", filepath.Join(root, b.Path), b.Filename
	default:
		return filepath.Join(root, b.Path, b.Filename), "", ""
	}
}

func (c *Cache) readSource(b store.Book) ([]byte, string, error) {
	plainPath, archivePath, entryName := ResolveSource(b, c.cfg.RootLib)
	if plainPath != "" {
		p := plainPath
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, "", err
		}
		if fi, err := os.Stat(p); err == nil {
			return data, strconv.FormatInt(fi.Size(), 10), nil
		}
		return data, strconv.FormatInt(b.Filesize, 10), nil
	}
	return readZipEntryFile(archivePath, entryName)
}

func readZipEntryFile(archivePath, entryName string) ([]byte, string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return nil, "", err
	}
	for _, zf := range zr.File {
		if zf.Name == entryName {
			rc, err := zf.Open()
			if err != nil {
				return nil, "", err
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				return nil, "", err
			}
			return data, strconv.FormatInt(int64(zf.UncompressedSize64), 10), nil
		}
	}
	return nil, "", fmt.Errorf("entry not found: %s", entryName)
}

func (c *Cache) ensure(ctx context.Context, uid uint64) (*result, error) {
	var book store.Book
	err := c.st.View(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, uid)
		if !ok || b.Avail == 0 {
			return ErrBookNotFound
		}
		book = b
		return nil
	})
	if err != nil {
		return nil, err
	}

	if rec, ok := c.getLatest(uid); ok &&
		rec.Stamp != "" && rec.Path == book.Path && rec.Filename == book.Filename {
		if res, hit := c.serveCached(uid, rec.Stamp); hit {
			return res, nil
		}
	}

	src, stamp, err := c.readSource(book)
	if err != nil {
		return &result{Thumb: NoCover(), NoCover: true}, nil
	}
	if res, hit := c.serveCached(uid, stamp); hit {
		c.putLatest(uid, stamp, book)
		return res, nil
	}

	c.sem <- struct{}{}
	defer func() { <-c.sem }()
	res, err := c.extractAndStore(ctx, book, uid, stamp, src)
	if err == nil {
		c.putLatest(uid, stamp, book)
	}
	return res, err
}

func (c *Cache) serveCached(uid uint64, stamp string) (*result, bool) {
	m, has := c.getMark(uid, stamp)
	if !has {
		return nil, false
	}
	if m.State == "none" {
		return &result{Thumb: NoCover(), NoCover: true}, true
	}
	if m.State != "ok" || m.Jpg+m.Orig <= 0 {
		return nil, false
	}
	jpgPath, origPath := c.filePaths(uid, stamp)
	thumb, err1 := os.ReadFile(jpgPath)
	orig, err2 := os.ReadFile(origPath)
	if err1 != nil || err2 != nil {
		return nil, false
	}
	c.touch(uid, stamp)
	mime := m.Mime
	if mime == "" {
		mime = "image/jpeg"
	}
	return &result{Thumb: thumb, Orig: orig, OrigMime: mime}, true
}

func (c *Cache) extractAndStore(ctx context.Context, book store.Book, uid uint64, stamp string, src []byte) (*result, error) {
	none := &result{Thumb: NoCover(), NoCover: true}
	raw, err := Extract(src, book.Filename)
	if err != nil || len(raw) == 0 {
		c.putMark(uid, stamp, mark{State: "none"})
		return none, nil
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		c.putMark(uid, stamp, mark{State: "none"})
		return none, nil
	}
	thumbBytes, err := encodeThumb(img, c.cfg.CoverThumbSize, c.cfg.CoverQuality)
	if err != nil {
		c.putMark(uid, stamp, mark{State: "none"})
		return none, nil
	}
	if err := os.MkdirAll(c.shardDir(uid), 0o755); err != nil {
		return nil, err
	}
	jpgPath, origPath := c.filePaths(uid, stamp)
	if err := atomicWrite(jpgPath, thumbBytes); err != nil {
		return nil, err
	}
	if err := atomicWrite(origPath, raw); err != nil {
		return nil, err
	}
	mime := coverMime(format)
	c.putMark(uid, stamp, mark{
		State:  "ok",
		Mime:   mime,
		Access: time.Now().Unix(),
		Jpg:    int64(len(thumbBytes)),
		Orig:   int64(len(raw)),
	})
	c.enforceLimit()
	return &result{Thumb: thumbBytes, Orig: raw, OrigMime: mime}, nil
}

func (c *Cache) HasCover(uid uint64) bool {
	rec, ok := c.getLatest(uid)
	if !ok {
		return false
	}
	m, ok := c.getMark(uid, rec.Stamp)
	return ok && m.State == "ok"
}

func (c *Cache) Thumbnail(ctx context.Context, uid uint64) (*result, error) {
	return c.ensure(ctx, uid)
}

func (c *Cache) FullCover(ctx context.Context, uid uint64) (*result, error) {
	res, err := c.ensure(ctx, uid)
	if err != nil {
		return nil, err
	}
	if res.NoCover || len(res.Orig) == 0 {
		return nil, ErrNoCover
	}
	return res, nil
}

func (c *Cache) touch(uid uint64, stamp string) {
	now := time.Now()
	jpgPath, origPath := c.filePaths(uid, stamp)
	os.Chtimes(jpgPath, now, now)
	os.Chtimes(origPath, now, now)
	m, has := c.getMark(uid, stamp)
	if !has {
		return
	}
	m.Access = now.Unix()
	c.putMark(uid, stamp, m)
}

func atomicWrite(p string, data []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (c *Cache) enforceLimit() {
	c.mu.Lock()
	defer c.mu.Unlock()
	type ent struct {
		key    string
		access int64
		size   int64
		files  []string
	}
	var ents []ent
	var total int64
	c.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var m mark
			if json.Unmarshal(v, &m) != nil {
				return nil
			}
			if m.State != "ok" || m.Jpg+m.Orig <= 0 {
				return nil
			}
			total += m.Jpg + m.Orig
			uidStr, stamp, ok := strings.Cut(string(k), "/")
			if !ok {
				return nil
			}
			uid, err := strconv.ParseUint(uidStr, 10, 64)
			if err != nil {
				return nil
			}
			jpg, orig := c.filePaths(uid, stamp)
			ents = append(ents, ent{
				key: string(k), access: m.Access, size: m.Jpg + m.Orig,
				files: []string{jpg, orig},
			})
			return nil
		})
	})
	if total <= c.limit {
		return
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].access < ents[j].access })
	for _, e := range ents {
		if total <= c.limit {
			break
		}
		for _, f := range e.files {
			os.Remove(f)
		}
		c.st.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte("covers"))
			if b == nil {
				return nil
			}
			return b.Delete([]byte(e.key))
		})
		total -= e.size
	}
}
