package util

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/config"
	"gosopds/internal/settings"
	"gosopds/internal/store"
)

var clearBuckets = []string{
	"catalog", "books", "uidmap", "cat_books",
	"author_books", "genre_books", "series_books",
	"authors", "authors_upper", "genres", "series", "series_upper",
	"lookup", "counter",
	"inp_stamps", "covers", "shelves",
	"tok", "chars", "ttl", "tuid", "dkey",
	"torrent", "tgchats",
}

func Run(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: gosopds util <clear|info|setconf|getconf|adduser> [args]")
	}

	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	switch args[0] {
	case "info":
		return info(st)
	case "clear":
		return clear(st)
	case "setconf":
		if len(args) < 2 || !strings.Contains(args[1], "=") {
			return fmt.Errorf("usage: gosopds util setconf KEY=VALUE")
		}
		kv := strings.SplitN(args[1], "=", 2)
		return setconf(st, kv[0], kv[1])
	case "getconf":
		if len(args) < 2 {
			return fmt.Errorf("usage: gosopds util getconf KEY")
		}
		return getconf(st, args[1])
	case "adduser":
		if len(args) < 3 {
			return fmt.Errorf("usage: gosopds util adduser USERNAME PASSWORD")
		}
		return adduser(st, args[1], args[2])
	default:
		return fmt.Errorf("unknown util command: %s", args[0])
	}
}

func info(st *store.Store) error {
	return st.View(func(tx *bolt.Tx) error {
		buckets := []string{"books", "catalog", "authors", "genres", "series"}
		for _, b := range buckets {
			fmt.Printf("%-10s %d\n", b, store.Count(tx, b))
		}
		if c, ok := store.GetCounter(tx, "allbooks"); ok {
			fmt.Println("lastscan   ", c.UpdateTime)
		}
		ver := tx.Bucket([]byte("meta")).Get([]byte("schema_version"))
		fmt.Println("schema     ", string(ver))
		return nil
	})
}

func clear(st *store.Store) error {
	return st.Update(func(tx *bolt.Tx) error {
		for _, name := range clearBuckets {
			if err := tx.DeleteBucket([]byte(name)); err != nil {
				return err
			}
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		meta.Put([]byte("next_uid"), []byte("1"))
		meta.Delete([]byte("last_scan"))
		meta.Delete([]byte("idx_progress"))
		meta.Delete([]byte("idx_state"))
		meta.Delete([]byte("dkey_state"))
		return store.RebuildNameIndex(tx)
	})
}

func setconf(st *store.Store, key, value string) error {
	d, ok := settings.DefByKey(key)
	if !ok {
		return fmt.Errorf("unknown setting key %q", key)
	}
	value, err := settings.Validate(d, value)
	if err != nil {
		return fmt.Errorf("invalid value for %s (%s)", key, d.Type)
	}
	return st.Update(func(tx *bolt.Tx) error {
		raw, err := json.Marshal(store.Setting{Value: value, UpdateTime: time.Now().UTC().Format(time.RFC3339)})
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
}

func getconf(st *store.Store, key string) error {
	return st.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket([]byte("settings")).Get([]byte(key))
		if raw == nil {
			return fmt.Errorf("key not found: %s", key)
		}
		var s store.Setting
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		fmt.Println(s.Value)
		return nil
	})
}

func adduser(st *store.Store, username, password string) error {
	created, err := auth.EnsureUser(st, username, password, true)
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("user already exists: %s", username)
	}
	fmt.Println("user created:", username)
	return nil
}
