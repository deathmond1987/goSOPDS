package scan

import (
	"os"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func TestFindPendingInpx(t *testing.T) {
	lib := t.TempDir()
	if err := os.MkdirAll(filepath.Join(lib, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	buildInpx(t, filepath.Join(lib, "a.inpx"), "rec\n")
	buildInpx(t, filepath.Join(lib, "sub", "b.inpx"), "rec\n")
	if err := os.WriteFile(filepath.Join(lib, "c.fb2"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "t.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Config{RootLib: lib}

	pending := FindPendingInpx(st, cfg)
	if len(pending) != 2 {
		t.Fatalf("pending = %d, want 2: %+v", len(pending), pending)
	}

	err = st.Update(func(tx *bolt.Tx) error {
		fi, err := os.Stat(filepath.Join(lib, "a.inpx"))
		if err != nil {
			return err
		}
		return store.UpsertCatalogNode(tx, store.CatalogNode{
			Path: "a.inpx", Name: "a.inpx", Parent: ".",
			CatType: store.CatInpx, Size: fi.Size(),
		}, true)
	})
	if err != nil {
		t.Fatal(err)
	}
	pending = FindPendingInpx(st, cfg)
	if len(pending) != 1 || pending[0].Rel != "sub/b.inpx" {
		t.Fatalf("pending after mark = %+v", pending)
	}

	buildInpx(t, filepath.Join(lib, "a.inpx"), "rec2\nrec3\n")
	pending = FindPendingInpx(st, cfg)
	if len(pending) != 2 {
		t.Fatalf("pending after resize = %d, want 2", len(pending))
	}
}
