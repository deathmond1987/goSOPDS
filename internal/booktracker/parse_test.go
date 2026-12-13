package booktracker

import (
	"strings"
	"testing"
)

func TestParseTopicID(t *testing.T) {
	for _, tc := range []struct {
		raw string
		id  string
	}{
		{"46979", "46979"},
		{"https://booktracker.org/viewtopic.php?t=46979", "46979"},
		{"https://booktracker.org/viewtopic.php?sid=abc&t=42", "42"},
		{"  https://booktracker.org/viewtopic.php?t=1  ", "1"},
	} {
		id, err := parseTopicID(tc.raw)
		if err != nil || id != tc.id {
			t.Errorf("parseTopicID(%q) = %q, %v", tc.raw, id, err)
		}
	}
	for _, raw := range []string{"", "не-url", "https://booktracker.org/viewtopic.php", "https://x.ru/?t=abc"} {
		if _, err := parseTopicID(raw); err == nil {
			t.Errorf("parseTopicID(%q): want error", raw)
		}
	}
}

func TestTopicURLFor(t *testing.T) {
	full := "https://booktracker.org/viewtopic.php?t=46979"
	got, err := topicURLFor(full, "46979")
	if err != nil || got != full {
		t.Errorf("topicURLFor(full) = %q, %v", got, err)
	}
	want := defaultBase + "/viewtopic.php?t=46979"
	got, err = topicURLFor("46979", "46979")
	if err != nil || got != want {
		t.Errorf("topicURLFor(id) = %q, %v, want %q", got, err, want)
	}
	if _, err := topicURLFor("http://booktracker.org/viewtopic.php?t=46979", "46979"); err == nil {
		t.Error("topicURLFor(http remote): want error (BUG-69)")
	}
	if _, err := topicURLFor("http://127.0.0.1:8080/viewtopic.php?t=1", "1"); err != nil {
		t.Errorf("topicURLFor(http loopback): unexpected error %v", err)
	}
	if _, err := topicURLFor("http://[::1]/viewtopic.php?t=1", "1"); err != nil {
		t.Errorf("topicURLFor(http loopback v6): unexpected error %v", err)
	}
}

func TestFirstPostHTML(t *testing.T) {
	const hashA = "aabbccddeeff00112233445566778899aabbccdd"
	const hashB = "11223344556677889900aabbccddeeff00112233"
	html := `<html><body>
<div class="post"><td class="message td2"><a href="magnet:?xt=urn:btih:` + hashA + `">раздача</a></td></div>
<div class="post"><td class="message td2">цитата из ответа: <a href="magnet:?xt=urn:btih:` + hashB + `">чужой magnet</a></td></div>
</body></html>`
	got := ExtractMagnets(html)
	if len(got) != 1 || got[0].Hash != hashA {
		t.Errorf("refs = %+v, want only first-post magnet %s", got, hashA)
	}
}

func TestExtractMagnets(t *testing.T) {
	const hashA = "aabbccddeeff00112233445566778899aabbccdd"
	const hashB = "11223344556677889900aabbccddeeff00112233"
	html := `<html><body>
<a href="magnet:?xt=urn:btih:` + strings.ToUpper(hashA) + `&amp;tr=http%3A%2F%2Fbt.booktracker.work%2Fann%3Fmagnet">Скачать раздачу по magnet-ссылке · 548,32 GB</a>
<a href="l.php?u=magnet%3A%3Fxt%3Durn%3Aftih">мусор</a>
<a href="magnet:?xt=urn:btih:` + hashB + `&amp;tr=http%3A%2F%2Fbt.booktracker.work%2Fann%3Fmagnet">второй</a>
<a href="magnet:?xt=urn:btih:` + hashA + `&amp;tr=http%3A%2F%2Fbt.booktracker.work%2Fann%3Fmagnet">дубль</a>
</body></html>`
	got := ExtractMagnets(html)
	if len(got) != 2 {
		t.Fatalf("refs = %d, want 2: %+v", len(got), got)
	}
	if got[0].Hash != hashA || got[1].Hash != hashB {
		t.Errorf("order/hash = %+v", got)
	}
	if !strings.HasPrefix(got[0].Magnet, "magnet:?xt=urn:btih:"+hashA) {
		t.Errorf("magnet = %q", got[0].Magnet)
	}
}

func TestExtractMagnetsEncoded(t *testing.T) {
	const hashA = "aabbccddeeff00112233445566778899aabbccdd"
	enc := "magnet%3A%3Fxt%3Durn%3Abtih%3A" + hashA + "%26tr%3Dhttp%253A%252F%252Fbt.example"
	html := `<a href="#">` + enc + `</a>`
	got := ExtractMagnets(html)
	if len(got) != 1 || got[0].Hash != hashA {
		t.Fatalf("refs = %+v", got)
	}
	if !strings.HasPrefix(got[0].Magnet, "magnet:?xt=urn:btih:"+hashA) {
		t.Errorf("decoded magnet = %q", got[0].Magnet)
	}
}

func TestExtractMagnetsEmpty(t *testing.T) {
	if got := ExtractMagnets(`<html><body>нет ссылок</body></html>`); len(got) != 0 {
		t.Errorf("refs = %+v", got)
	}
}

func TestPickLatest(t *testing.T) {
	const hashA = "aabbccddeeff00112233445566778899aabbccdd"
	const hashB = "11223344556677889900aabbccddeeff00112233"
	found := []MagnetRef{{Magnet: "m1", Hash: hashA}, {Magnet: "m2", Hash: hashB}}
	if pick := PickLatest(found, hashA); pick != nil {
		t.Errorf("current in topic: pick = %+v, want nil", pick)
	}
	if pick := PickLatest(found, hashB); pick != nil {
		t.Errorf("current in topic: pick = %+v, want nil", pick)
	}
	pick := PickLatest(found, "ffffffffffffffffffffffffffffffffffffffff")
	if pick == nil || pick.Hash != hashB {
		t.Errorf("update: pick = %+v, want last (%s)", pick, hashB)
	}
	pick = PickLatest(found, "")
	if pick == nil || pick.Hash != hashB {
		t.Errorf("empty current: pick = %+v, want last (%s)", pick, hashB)
	}
	if pick := PickLatest(nil, ""); pick != nil {
		t.Errorf("empty found: pick = %+v, want nil", pick)
	}
}
