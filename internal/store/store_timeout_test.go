package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestOpenWithTimeoutFailsFastWhenLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locked.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = OpenWithTimeout(path, 100*time.Millisecond)
	elapsed := time.Since(start)
	if !errors.Is(err, bolt.ErrTimeout) {
		st.Close()
		t.Fatalf("locked open: err = %v, want bolt.ErrTimeout", err)
	}
	if elapsed > 2*time.Second {
		st.Close()
		t.Fatalf("locked open waited %s, want fail-fast", elapsed.Round(10*time.Millisecond))
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := OpenWithTimeout(path, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	err = st2.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("meta")) == nil {
			return errors.New("meta bucket missing")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
