package store

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestStoreOpenAndPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "data", "sopds.bolt")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.Path() != p {
		t.Errorf("Path = %q, want %q", st.Path(), p)
	}
	if err := st.Ping(); err != nil {
		t.Fatal(err)
	}
	err = st.View(func(tx *bolt.Tx) error {
		for _, name := range Buckets {
			if tx.Bucket([]byte(name)) == nil {
				t.Errorf("bucket %q missing", name)
			}
		}
		ver := tx.Bucket([]byte("meta")).Get([]byte("schema_version"))
		if string(ver) != strconv.Itoa(SchemaVersion) {
			t.Errorf("schema_version = %q, want %d", ver, SchemaVersion)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStoreOpenSchemaMismatch(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sopds.bolt")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("meta")).Put([]byte("schema_version"), []byte("999"))
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	if _, err := Open(p); err == nil || !strings.Contains(err.Error(), "schema version mismatch") {
		t.Errorf("expected schema mismatch, got %v", err)
	}
}

func TestStoreOpenMigrateV1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sopds.bolt")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		if err := tx.DeleteBucket([]byte("ttl")); err != nil {
			return err
		}
		if err := tx.DeleteBucket([]byte("tuid")); err != nil {
			return err
		}
		return tx.Bucket([]byte("meta")).Put([]byte("schema_version"), []byte("1"))
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = Open(p)
	if err != nil {
		t.Fatalf("migrate v1: %v", err)
	}
	defer st.Close()
	err = st.View(func(tx *bolt.Tx) error {
		ver := tx.Bucket([]byte("meta")).Get([]byte("schema_version"))
		if string(ver) != strconv.Itoa(SchemaVersion) {
			t.Errorf("schema_version = %q, want %d", ver, SchemaVersion)
		}
		for _, name := range []string{"ttl", "tuid"} {
			if tx.Bucket([]byte(name)) == nil {
				t.Errorf("bucket %q missing after migration", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStoreOpenInvalidPath(t *testing.T) {
	dir := t.TempDir()
	occupied := filepath.Join(dir, "occupied.db")
	if err := os.MkdirAll(occupied, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(occupied); err == nil {
		t.Error("opening a directory must fail")
	}
}
