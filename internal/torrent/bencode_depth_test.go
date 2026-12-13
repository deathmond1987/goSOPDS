package torrent

import (
	"strings"
	"testing"
	"time"
)

func deepNest(depth int) []byte {
	return append([]byte(strings.Repeat("l", depth)), []byte(strings.Repeat("e", depth))...)
}

func TestBdecodeRejectsDeepNesting(t *testing.T) {
	start := time.Now()
	_, err := bdecode(deepNest(2_000_000))
	if err == nil {
		t.Fatal("deeply nested payload must be rejected")
	}
	if !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("err = %v, want a depth error", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("rejection must be immediate, took %s", elapsed)
	}
}

func TestBdecodeDepthBoundary(t *testing.T) {
	if _, _, err := bdecodeAt(deepNest(maxBencodeDepth), 0); err != nil {
		t.Fatalf("depth %d must be accepted: %v", maxBencodeDepth, err)
	}
	if _, _, err := bdecodeAt(deepNest(maxBencodeDepth+1), 0); err == nil {
		t.Fatalf("depth %d must be rejected", maxBencodeDepth+1)
	}
}

func TestBdecodeAcceptsRealisticDepth(t *testing.T) {
	info := map[string]any{
		"name":         "Pack",
		"piece length": int64(65536),
		"pieces":       strings.Repeat("\x01", 40),
		"files": []any{
			map[string]any{"length": int64(10), "path": []any{"dir", "a.fb2"}},
			map[string]any{"length": int64(20), "path": []any{"dir", "sub", "b.fb2"}},
		},
		"ut pweb": []any{map[string]any{"url": "http://127.0.0.1:8080/pack"}},
	}
	data, err := bdecode(buildTorrent(info))
	if err != nil {
		t.Fatalf("realistic torrent must decode: %v", err)
	}
	root, ok := data.(map[string]any)
	if !ok {
		t.Fatalf("root type = %T", data)
	}
	if _, ok := root["info"].(map[string]any); !ok {
		t.Fatalf("info type = %T", root["info"])
	}
}

func TestParseTorrentRejectsDeepNesting(t *testing.T) {
	if _, err := ParseTorrent(deepNest(2_000_000)); err == nil {
		t.Fatal("ParseTorrent must reject a deeply nested payload")
	}
}
