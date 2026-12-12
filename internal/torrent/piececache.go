package torrent

import (
	"encoding/json"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

type fileStamp struct {
	Size  int64 `json:"size"`
	Mtime int64 `json:"mtime"`
	Ok    bool  `json:"ok"`
}

type PieceCache struct {
	st *store.Store
}

func pieceCacheKey(rel string) string {
	return "vf:" + rel
}

func (c *PieceCache) Get(rel string) (fileStamp, bool) {
	var (
		s     fileStamp
		found bool
	)
	_ = c.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		if b == nil {
			return nil
		}
		if v := b.Get([]byte(pieceCacheKey(rel))); v != nil {
			found = true
			_ = json.Unmarshal(v, &s)
		}
		return nil
	})
	return s, found
}

func (c *PieceCache) Put(rel string, s fileStamp) {
	raw, _ := json.Marshal(s)
	_ = c.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketName))
		if b == nil {
			return nil
		}
		return b.Put([]byte(pieceCacheKey(rel)), raw)
	})
}
