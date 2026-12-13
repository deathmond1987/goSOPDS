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

const backfillChunk = 5000

func BackfillTitles(ctx context.Context, st *store.Store, log *slog.Logger) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	skip := false
	full := false
	if err := st.View(func(tx *bolt.Tx) error {
		skip = indexReady(tx)
		b := tx.Bucket([]byte("tok"))
		full = b == nil
		if b != nil {
			k, _ := b.Cursor().First()
			full = k == nil
		}
		return nil
	}); err != nil {
		log.Error("title index backfill: state check failed", "error", err)
		return
	}
	if skip {
		return
	}
	names := []string{"ttl", "tuid", "dkey"}
	if full {
		names = append(names, "tok", "chars")
	}
	if err := st.Update(func(tx *bolt.Tx) error {
		for _, name := range names {
			if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		log.Error("title index backfill: bucket check failed", "error", err)
		return
	}
	log.Info("title index backfill started", "chunk", backfillChunk)
	start := time.Now()
	total := 0
	for {
		if ctx.Err() != nil {
			log.Warn("title index backfill interrupted", "processed", total)
			return
		}
		var (
			nextKey   string
			finished  bool
			processed int
		)
		err := st.Update(func(tx *bolt.Tx) error {
			if indexReady(tx) {
				finished = true
				return nil
			}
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
			for ; k != nil && processed < backfillChunk; k, v = c.Next() {
				var b struct {
					UID     uint64 `json:"uid"`
					Title   string `json:"title"`
					Docdate string `json:"docdate"`
					Avail   int    `json:"avail"`
				}
				if err := json.Unmarshal(v, &b); err != nil {
					continue
				}
				if full {
					if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
						return err
					}
				} else if err := putTitleEntries(tx, SearchTitle(b.Title), b.Title, b.Docdate, b.Avail, b.UID); err != nil {
					return err
				}
				processed++
				nextKey = string(k)
			}
			if k == nil {
				finished = true
			}
			if err := meta.Put([]byte("idx_state"), []byte("building")); err != nil {
				return err
			}
			if nextKey != "" {
				return meta.Put([]byte("idx_progress"), []byte(nextKey))
			}
			return nil
		})
		if err != nil {
			log.Error("title index backfill: chunk failed", "error", err)
			return
		}
		total += processed
		if finished {
			break
		}
	}
	err := st.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte("meta"))
		if err := meta.Delete([]byte("idx_progress")); err != nil {
			return err
		}
		if err := meta.Put([]byte("dkey_state"), []byte("done")); err != nil {
			return err
		}
		return meta.Put([]byte("idx_state"), []byte("done"))
	})
	if err != nil {
		log.Error("title index backfill: finalize failed", "error", err)
		return
	}
	log.Info("title index backfill finished", "books", total, "elapsed", time.Since(start).Round(time.Millisecond))
}
