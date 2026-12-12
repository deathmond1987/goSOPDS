package rutracker

import (
	"strings"
	"testing"
)

func TestParseTopicID(t *testing.T) {
	ok := map[string]string{
		"5462398": "5462398",
		"https://rutracker.org/forum/viewtopic.php?t=5462398":         "5462398",
		"https://rutracker.org/forum/viewtopic.php?t=5462398&sid=abc": "5462398",
		"http://127.0.0.1:9876/forum/viewtopic.php?t=42":              "42",
	}
	for in, want := range ok {
		got, err := parseTopicID(in)
		if err != nil {
			t.Errorf("parseTopicID(%q): unexpected error %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseTopicID(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"", "   ", "https://rutracker.org/forum/viewtopic.php", "abc", "viewtopic.php?t=xx"} {
		if _, err := parseTopicID(in); err == nil {
			t.Errorf("parseTopicID(%q): expected error", in)
		}
	}
}

func TestTopicURLFor(t *testing.T) {
	got, err := topicURLFor("5462398", "5462398")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://rutracker.org/forum/viewtopic.php?t=5462398" {
		t.Errorf("got %q", got)
	}
	got, _ = topicURLFor("http://127.0.0.1:1/forum/viewtopic.php?t=7", "7")
	if got != "http://127.0.0.1:1/forum/viewtopic.php?t=7" {
		t.Errorf("full URL must pass through, got %q", got)
	}
}

const hashA = "0123456789abcdef0123456789abcdef01234567"
const hashB = "fedcba9876543210fedcba9876543210fedcba98"

func TestExtractMagnets(t *testing.T) {
	html := `<html><body>
<div class="content">Первый пост:
<a href="magnet:?xt=urn:btih:` + hashA + `&amp;dn=Collection&amp;tr=udp%3A%2F%2Ftracker.example">magnet</a>
</div>
<div class="content">Ответ:
<a href="https://rutracker.org/forum/dl.php?u=magnet%3A%3Fxt%3Durn%3Abtih%3A` + strings.ToUpper(hashB) + `%26dn%3DSecond">скачать</a>
<a href="magnet:?xt=urn:btih:` + hashA + `&amp;dn=Collection">дубль первого</a>
</div>
</body></html>`
	got := ExtractMagnets(html)
	if len(got) != 2 {
		t.Fatalf("expected 2 unique magnets, got %d: %+v", len(got), got)
	}
	if got[0].Hash != hashA {
		t.Errorf("first = %q, want %q", got[0].Hash, hashA)
	}
	if got[1].Hash != hashB {
		t.Errorf("second = %q, want %q", got[1].Hash, hashB)
	}
	if !strings.HasPrefix(strings.ToLower(got[0].Magnet), "magnet:?xt=urn:btih:"+hashA) {
		t.Errorf("magnet not normalized: %q", got[0].Magnet)
	}
	if strings.Contains(got[0].Magnet, "&amp;") {
		t.Errorf("HTML entities not decoded: %q", got[0].Magnet)
	}
}

func TestExtractMagnetsBase32(t *testing.T) {
	html := `<a href="magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">x</a>`
	got := ExtractMagnets(html)
	if len(got) != 1 {
		t.Fatalf("expected 1, got %d", len(got))
	}
	if want := strings.Repeat("00", 20); got[0].Hash != want {
		t.Errorf("base32 hash not converted to hex40: %q, want %q", got[0].Hash, want)
	}
}

func TestExtractMagnetsNone(t *testing.T) {
	if got := ExtractMagnets(`<html>нет ссылок</html>`); len(got) != 0 {
		t.Errorf("expected none, got %+v", got)
	}
}

func TestExtractTorrentLinks(t *testing.T) {
	html := `<html><body>
<a href="../../dl.php?t=42">Скачать торрент</a>
<a href="/forum/dl.php?t=42&amp;foo=1">торрент</a>
<a href="https://mirror.example/dl.php?t=7">зеркало</a>
<a href="forum/l.php?u=https%3A%2F%2Ffiles.example%2Fpack.torrent">прямой</a>
<a href="forum/l.php?u=magnet%3A%3Fxt%3Durn%3Abtih%3A` + hashA + `">магнит не трогать</a>
</body></html>`
	got := ExtractTorrentLinks(html, "http://srv/forum/viewtopic.php?t=42")
	want := []string{
		"http://srv/dl.php?t=42",
		"http://srv/forum/dl.php?t=42&foo=1",
		"https://mirror.example/dl.php?t=7",
		"https://files.example/pack.torrent",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d links, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestExtractTorrentLinksNone(t *testing.T) {
	got := ExtractTorrentLinks(`<a href="magnet:?xt=urn:btih:`+hashA+`">m</a>`, "http://srv/forum/viewtopic.php?t=42")
	if len(got) != 0 {
		t.Errorf("expected none, got %v", got)
	}
	if got := ExtractTorrentLinks(`<a href="dl.php?t=1">x</a>`, "not a url"); got != nil {
		t.Errorf("invalid topic URL must yield nil, got %v", got)
	}
}

func TestPickLatest(t *testing.T) {
	found := []MagnetRef{
		{Magnet: "m1", Hash: hashA},
		{Magnet: "m2", Hash: hashB},
	}
	if p := PickLatest(found, ""); p == nil || p.Hash != hashB {
		t.Errorf("empty current: want last (%q), got %+v", hashB, p)
	}
	if p := PickLatest(found, hashA); p != nil {
		t.Errorf("current A present in topic: want nil, got %+v", p)
	}
	if p := PickLatest(found, hashB); p != nil {
		t.Errorf("current B present in topic: want nil, got %+v", p)
	}
	if p := PickLatest(found, "other"); p == nil || p.Hash != hashB {
		t.Errorf("current absent: want last (%q), got %+v", hashB, p)
	}
	if p := PickLatest(nil, ""); p != nil {
		t.Errorf("empty found: want nil, got %+v", p)
	}
}
