package util

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestUtilInfoAndClear(t *testing.T) {
	st := testStore(t)
	if err := info(st); err != nil {
		t.Fatal(err)
	}
	if err := clear(st); err != nil {
		t.Fatal(err)
	}
	err := st.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists([]byte("probe")); err != nil {
			return err
		}
		return tx.Bucket([]byte("books")).Put([]byte("seed"), []byte("book"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := clear(st); err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("probe")) == nil {
			t.Error("clear must not drop unknown buckets")
		}
		n := 0
		tx.Bucket([]byte("books")).ForEach(func(_, _ []byte) error {
			n++
			return nil
		})
		if n != 0 {
			t.Errorf("books bucket not emptied: %d keys", n)
		}
		raw := tx.Bucket([]byte("meta")).Get([]byte("next_uid"))
		if string(raw) != "1" {
			t.Errorf("next_uid = %q, want 1", raw)
		}
		if tx.Bucket([]byte("meta")).Get([]byte("last_scan")) != nil {
			t.Error("last_scan not cleared")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUtilSetGetConf(t *testing.T) {
	st := testStore(t)
	if err := getconf(st, "MISSING"); err == nil {
		t.Error("getconf on missing key must fail")
	}
	if err := setconf(st, "GOSOPDS_TITLE", "Моя библиотека"); err != nil {
		t.Fatal(err)
	}
	if err := getconf(st, "GOSOPDS_TITLE"); err != nil {
		t.Fatal(err)
	}
	err := st.View(func(tx *bolt.Tx) error {
		if len(tx.Bucket([]byte("settings")).Get([]byte("GOSOPDS_TITLE"))) == 0 {
			t.Error("setting not persisted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUtilAddUser(t *testing.T) {
	st := testStore(t)
	if err := adduser(st, "admin", "secret123"); err != nil {
		t.Fatal(err)
	}
	if err := adduser(st, "admin", "secret123"); err == nil {
		t.Error("duplicate user must fail")
	}
	for _, bad := range []string{"", "a/b", "a b", " lead", string(make([]byte, 0))} {
		if bad == "" {
			continue
		}
		if err := adduser(st, bad, "secret123"); err == nil {
			t.Errorf("username %q must fail", bad)
		}
	}
	if err := adduser(st, strings.Repeat("a", 129), "secret123"); err == nil {
		t.Error("too long username must fail")
	}
	if err := adduser(st, "user2", "abc"); err == nil {
		t.Error("short password must fail")
	}
}

func TestUtilRunDispatch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOSOPDS_DATA_DIR", dir)
	ctx := context.Background()
	if err := Run(ctx, nil); err == nil {
		t.Error("no args must fail")
	}
	if err := Run(ctx, []string{"bogus"}); err == nil {
		t.Error("unknown command must fail")
	}
	if err := Run(ctx, []string{"setconf"}); err == nil {
		t.Error("setconf without args must fail")
	}
	if err := Run(ctx, []string{"setconf", "NOEQ"}); err == nil {
		t.Error("setconf without = must fail")
	}
	if err := Run(ctx, []string{"getconf"}); err == nil {
		t.Error("getconf without args must fail")
	}
	if err := Run(ctx, []string{"adduser", "only"}); err == nil {
		t.Error("adduser without password must fail")
	}
	if err := Run(ctx, []string{"info"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"setconf", "GOSOPDS_MAXITEMS=25"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"getconf", "GOSOPDS_MAXITEMS"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"adduser", "cliuser", "secret123"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"clear"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sopds.bolt")); err != nil {
		t.Errorf("db file: %v", err)
	}
}

// BUG-77: util clear — полный сброс индекса — обязан очищать и состояние
// торрента, и подписки чатов, иначе engine.tick пропускает ресинк.
func TestUtilClearResetsTorrentAndChats(t *testing.T) {
	st := testStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket([]byte("torrent")).Put([]byte("magnet1"), []byte(`{"state":"done"}`)); err != nil {
			return err
		}
		return tx.Bucket([]byte("tgchats")).Put([]byte("-100123"), []byte(`{"chat_id":-100123}`))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := clear(st); err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		if n := store.Count(tx, "torrent"); n != 0 {
			t.Errorf("torrent bucket not cleared: %d keys", n)
		}
		if n := store.Count(tx, "tgchats"); n != 0 {
			t.Errorf("tgchats bucket not cleared: %d keys", n)
		}
		if tx.Bucket([]byte("torrent")) == nil || tx.Bucket([]byte("tgchats")) == nil {
			t.Error("buckets must be recreated after clear")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
