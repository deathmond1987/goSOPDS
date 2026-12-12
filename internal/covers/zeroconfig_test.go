package covers

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func TestCacheZeroConfigDefaults(t *testing.T) {
	st := newTestStore(t, t.TempDir())
	c := NewCache(st, config.Config{})
	if got := cap(c.sem); got != 3 {
		t.Errorf("sem cap = %d, want 3", got)
	}
	if c.limit != int64(512)<<20 {
		t.Errorf("limit = %d, want %d", c.limit, int64(512)<<20)
	}
}

func TestCacheZeroConfigExtractsCover(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")
	if err := os.MkdirAll(filepath.Join(rootLib, "Lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	cover := makeJPEG(t, 120, 160)
	fb2 := makeFB2("img0", b64(cover), "")
	if err := os.WriteFile(filepath.Join(rootLib, "Lib", "book.fb2"), fb2, 0o644); err != nil {
		t.Fatal(err)
	}
	st := newTestStore(t, dataDir)
	putTestBook(t, st, store.Book{
		UID: 7, Filename: "book.fb2", Path: "Lib", Catalog: "Lib",
		Ext: "fb2", CatType: store.CatNormal, Avail: 2, Filesize: int64(len(fb2)),
	})
	c := NewCache(st, config.Config{DataDir: dataDir, RootLib: rootLib})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.Thumbnail(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if res.NoCover {
		t.Error("cover expected")
	}
	if len(res.Thumb) == 0 {
		t.Error("thumb empty")
	}
	if len(res.Orig) == 0 {
		t.Error("orig empty")
	}
}
