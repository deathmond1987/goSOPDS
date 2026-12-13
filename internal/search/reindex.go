package search

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

var reindexChunk = 5000

var reindexBuckets = []string{"tok", "chars", "ttl", "tuid", "dkey"}

func ReindexAll(ctx context.Context, st *store.Store, log *slog.Logger) (ReindexStats, error) {
	if err := ctx.Err(); err != nil {
		return ReindexStats{}, err
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	var total int
	if err := st.View(func(tx *bolt.Tx) error {
		total = store.Count(tx, "books")
		return nil
	}); err != nil {
		return ReindexStats{}, err
	}
	err := st.Update(func(tx *bolt.Tx) error {
		for _, name := range reindexBuckets {
			if err := tx.DeleteBucket([]byte(name)); err != nil {
				return err
			}
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Delete([]byte("idx_progress")); err != nil {
			return err
		}
		return meta.Put([]byte("idx_state"), []byte("building"))
	})
	if err != nil {
		return ReindexStats{}, err
	}
	log.Info("reindex started", "books", total, "chunk", reindexChunk)
	var stats ReindexStats
	done := 0
	start := time.Now()
	for {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		var (
			processed int
			live      int
			finished  bool
			nextKey   string
		)
		err := st.Update(func(tx *bolt.Tx) error {
			meta := tx.Bucket([]byte("meta"))
			bookmark := meta.Get([]byte("idx_progress"))
			c := tx.Bucket([]byte("books")).Cursor()
			var k, v []byte
			if len(bookmark) > 0 {
				k, v = c.Seek(bookmark)
				if k != nil && string(k) == string(bookmark) {
					k, v = c.Next()
				}
			} else {
				k, v = c.First()
			}
			for ; k != nil && processed < reindexChunk; k, v = c.Next() {
				var b struct {
					UID     uint64 `json:"uid"`
					Title   string `json:"title"`
					Docdate string `json:"docdate"`
					Avail   int    `json:"avail"`
				}
				if err := json.Unmarshal(v, &b); err != nil {
					continue
				}
				if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
					return err
				}
				if b.Avail != 0 {
					live++
				}
				processed++
				nextKey = string(k)
			}
			if k == nil {
				finished = true
			}
			if nextKey != "" {
				return meta.Put([]byte("idx_progress"), []byte(nextKey))
			}
			return nil
		})
		if err != nil {
			return stats, err
		}
		stats.Books += live
		done += processed
		log.Info("reindex progress", "indexed", done, "total", total)
		if finished {
			break
		}
	}
	err = st.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Delete([]byte("idx_progress")); err != nil {
			return err
		}
		stats.Tokens = countMetaKeys(tx.Bucket([]byte("tok")))
		stats.Facets = countMetaKeys(tx.Bucket([]byte("chars")))
		backfilled, err := store.BackfillBookRefs(tx)
		if err != nil {
			return err
		}
		stats.Backfilled = backfilled
		if err := meta.Put([]byte("dkey_state"), []byte("done")); err != nil {
			return err
		}
		return meta.Put([]byte("idx_state"), []byte("done"))
	})
	if err != nil {
		return stats, err
	}
	log.Info("reindex finished",
		"books", stats.Books,
		"tokens", stats.Tokens,
		"facets", stats.Facets,
		"backfilled", stats.Backfilled,
		"elapsed", time.Since(start).Round(time.Millisecond),
	)
	return stats, nil
}
