package torrent

import (
	"strings"
	"testing"
)

func TestBencodeRoundtrip(t *testing.T) {
	v := map[string]any{
		"announce": "http://tracker.example/announce",
		"info": map[string]any{
			"name":         "book",
			"piece length": int64(262144),
			"pieces":       strings.Repeat("x", 20),
			"length":       int64(1000),
		},
		"list": []any{int64(1), "two", []any{int64(3)}},
	}
	raw := bencode(v)
	got, err := bdecode(raw)
	if err != nil {
		t.Fatalf("bdecode: %v", err)
	}
	if string(bencode(got)) != string(raw) {
		t.Fatalf("roundtrip mismatch: %q != %q", bencode(got), raw)
	}
}

func TestBdecodeErrors(t *testing.T) {
	for _, bad := range []string{"", "i12xe", "l3:abc", "d3:ab c", "d1:a1:b1:a2:c", "3:ab", "xx"} {
		if _, err := bdecode([]byte(bad)); err == nil {
			t.Errorf("bdecode(%q): expected error", bad)
		}
	}
}

func TestParseMagnet(t *testing.T) {
	hexHash := "0123456789abcdef0123456789abcdef01234567"
	m, err := ParseMagnet("magnet:?xt=urn:btih:" + hexHash + "&dn=Book%20Name&tr=http%3A%2F%2Ftracker.example%2Fannounce")
	if err != nil {
		t.Fatalf("ParseMagnet: %v", err)
	}
	if m.InfoHash != hexHash {
		t.Errorf("info hash = %q, want %q", m.InfoHash, hexHash)
	}
	if m.DisplayName != "Book Name" {
		t.Errorf("display name = %q", m.DisplayName)
	}
	if len(m.Trackers) != 1 || m.Trackers[0] != "http://tracker.example/announce" {
		t.Errorf("trackers = %v", m.Trackers)
	}
}

func TestParseMagnetBase32(t *testing.T) {
	m, err := ParseMagnet("magnet:?xt=urn:btih:" + strings.Repeat("A", 32) + "&dn=x")
	if err != nil {
		t.Fatalf("ParseMagnet: %v", err)
	}
	if m.InfoHash != strings.Repeat("0", 40) {
		t.Errorf("info hash = %q, want 40 zeros", m.InfoHash)
	}
}

func TestParseMagnetUppercaseHex(t *testing.T) {
	up := strings.Repeat("AB", 20)
	m, err := ParseMagnet("magnet:?xt=urn:btih:" + up)
	if err != nil {
		t.Fatalf("ParseMagnet: %v", err)
	}
	if m.InfoHash != strings.ToLower(up) {
		t.Errorf("info hash = %q, want lowercase", m.InfoHash)
	}
}

func TestParseMagnetErrors(t *testing.T) {
	for _, bad := range []string{
		"",
		"http://example.com/x",
		"magnet:?dn=only-name",
		"magnet:?xt=urn:btmh:1220abcdef",
		"magnet:?xt=urn:btih:zz",
		"magnet:?xt=urn:btih:" + strings.Repeat("0", 41),
	} {
		if _, err := ParseMagnet(bad); err == nil {
			t.Errorf("ParseMagnet(%q): expected error", bad)
		}
	}
}

func buildTorrent(info map[string]any) []byte {
	return bencode(map[string]any{
		"announce": "http://tracker.example/announce",
		"info":     info,
	})
}

func TestParseTorrentSingleFile(t *testing.T) {
	info := map[string]any{
		"name":         "Big Book.fb2",
		"piece length": int64(262144),
		"pieces":       strings.Repeat("\x00", 20),
		"length":       int64(123456),
	}
	ti, err := ParseTorrent(buildTorrent(info))
	if err != nil {
		t.Fatalf("ParseTorrent: %v", err)
	}
	if ti.Name != "Big Book.fb2" {
		t.Errorf("name = %q", ti.Name)
	}
	if ti.Announce != "http://tracker.example/announce" {
		t.Errorf("announce = %q", ti.Announce)
	}
	if ti.TotalSize != 123456 || len(ti.Files) != 1 || ti.Files[0].Path != "Big Book.fb2" {
		t.Errorf("files = %+v total = %d", ti.Files, ti.TotalSize)
	}
	if ti.PieceLength != 262144 || ti.PieceCount != 1 {
		t.Errorf("pieces = %d x %d", ti.PieceCount, ti.PieceLength)
	}
	if len(ti.InfoHash) != 40 {
		t.Errorf("info hash = %q", ti.InfoHash)
	}
}

func TestParseTorrentMultiFile(t *testing.T) {
	info := map[string]any{
		"name":         "Pack",
		"piece length": int64(65536),
		"pieces":       strings.Repeat("\x01", 40),
		"files": []any{
			map[string]any{"length": int64(10), "path": []any{"dir", "a.fb2"}},
			map[string]any{"length": int64(20), "path": []any{"dir", "sub", "b.fb2"}},
		},
	}
	ti, err := ParseTorrent(buildTorrent(info))
	if err != nil {
		t.Fatalf("ParseTorrent: %v", err)
	}
	if ti.TotalSize != 30 || ti.PieceCount != 2 {
		t.Errorf("total = %d pieces = %d", ti.TotalSize, ti.PieceCount)
	}
	if len(ti.Files) != 2 || ti.Files[0].Path != "dir/a.fb2" || ti.Files[1].Path != "dir/sub/b.fb2" {
		t.Errorf("files = %+v", ti.Files)
	}
}

func TestParseTorrentErrors(t *testing.T) {
	cases := map[string][]byte{
		"root not dict":   bencode("str"),
		"no info":         bencode(map[string]any{"announce": "x"}),
		"no piece length": bencode(map[string]any{"info": map[string]any{"name": "x"}}),
		"bad pieces":      bencode(map[string]any{"info": map[string]any{"name": "x", "piece length": int64(1), "pieces": strings.Repeat("z", 21), "length": int64(1)}}),
	}
	for name, data := range cases {
		if _, err := ParseTorrent(data); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
