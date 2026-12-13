package bot

import (
	"fmt"
	"testing"
)

func TestHashCachesAreBounded(t *testing.T) {
	f := newFormatter(defaultBooksPerPage, defaultMaxAnnotation, nil)
	for i := 0; i < hashCacheLimit+10; i++ {
		query := fmt.Sprintf("запрос %d", i)
		f.putQueryHash(shortHash(query), query)
	}
	if n := len(f.queryHashCache); n > hashCacheLimit {
		t.Fatalf("queryHashCache grew to %d, limit is %d", n, hashCacheLimit)
	}
	latest := fmt.Sprintf("запрос %d", hashCacheLimit+9)
	if got := f.queryByHash(shortHash(latest)); got != latest {
		t.Fatalf("latest query lost: %q", got)
	}

	for i := 0; i < hashCacheLimit+10; i++ {
		f.seriesHash(fmt.Sprintf("серия %d", i))
	}
	if n := len(f.seriesHashCache); n > hashCacheLimit {
		t.Fatalf("seriesHashCache grew to %d, limit is %d", n, hashCacheLimit)
	}
	if got := f.seriesNameByHash(f.seriesHash("новая серия")); got != "новая серия" {
		t.Fatalf("latest series lost: %q", got)
	}
}

func TestShortHashIs64Bit(t *testing.T) {
	if got := shortHash("запрос"); len(got) != 16 {
		t.Fatalf("shortHash must be 16 hex chars (64 bits), got %q", got)
	}
	if shortHash("одно") == shortHash("два") {
		t.Fatal("different inputs must produce different hashes")
	}
}
