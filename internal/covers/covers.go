package covers

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func Run(ctx context.Context, args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "prewarm":
		return prewarm(ctx)
	case "cleanup":
		return cleanup()
	default:
		fmt.Fprintln(os.Stderr, "usage: gosopds covers <prewarm|cleanup>")
		return nil
	}
}

func prewarm(ctx context.Context) error {
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	c := NewCache(st, cfg)

	var uids []uint64
	err = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("books"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var bk store.Book
			if json.Unmarshal(v, &bk) != nil {
				return nil
			}
			if bk.Avail != 0 {
				uids = append(uids, bk.UID)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}

	var okCount, noneCount, errCount int64
	jobs := make(chan uint64)
	workers := cfg.CoverExtractConc
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for uid := range jobs {
				select {
				case <-ctx.Done():
					return
				default:
				}
				res, err := c.Thumbnail(ctx, uid)
				switch {
				case err != nil:
					atomic.AddInt64(&errCount, 1)
				case res.NoCover:
					atomic.AddInt64(&noneCount, 1)
				default:
					atomic.AddInt64(&okCount, 1)
				}
			}
		}()
	}
	for _, uid := range uids {
		select {
		case jobs <- uid:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return ctx.Err()
		}
	}
	close(jobs)
	wg.Wait()
	fmt.Printf("covers: books=%d cached=%d nocover=%d errors=%d\n",
		len(uids), okCount, noneCount, errCount)
	return nil
}

func cleanup() error {
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	var removed int64
	dir := cfg.CacheDir()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if os.Remove(p) == nil {
			atomic.AddInt64(&removed, 1)
		}
		return nil
	})

	var marks int
	st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("covers"))
		if b == nil {
			return nil
		}
		var keys [][]byte
		if err := b.ForEach(func(k, v []byte) error {
			keys = append(keys, append([]byte(nil), k...))
			return nil
		}); err != nil {
			return err
		}
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		marks = len(keys)
		return nil
	})
	fmt.Printf("covers: removed_files=%d cleared_marks=%d\n", removed, marks)
	return nil
}
