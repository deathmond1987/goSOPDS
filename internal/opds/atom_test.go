package opds

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestFeedRenderOmitsEmptyIcon(t *testing.T) {
	f := Feed{ID: "http://lib.example/opds/v2/", Title: "HomeLib", Self: "/opds/v2/", Start: "/opds/v2/"}
	out := string(f.Render())
	if strings.Contains(out, "<icon>") {
		t.Errorf("empty icon must be omitted: %s", out)
	}
	f.Icon = "/static/images/favicon.ico"
	out = string(f.Render())
	if !strings.Contains(out, "<icon>/static/images/favicon.ico</icon>") {
		t.Errorf("icon missing: %s", out)
	}
}

func TestFeedRenderDropsControlChars(t *testing.T) {
	f := Feed{
		ID:       "http://lib.example/opds/v2/",
		Title:    "Ti\x01tle",
		Subtitle: "Su\x00b\x1btitle",
		Icon:     "/static/images/favicon.ico",
	}
	out := string(f.Render())
	for i := 0; i < len(out); i++ {
		if c := out[i]; c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
			t.Fatalf("control byte 0x%02x leaked into feed", c)
		}
	}
	var probe struct {
		Title    string `xml:"title"`
		Subtitle string `xml:"subtitle"`
	}
	if err := xml.Unmarshal([]byte(out), &probe); err != nil {
		t.Fatalf("feed is not valid XML: %v", err)
	}
	if probe.Title != "Title" || probe.Subtitle != "Subtitle" {
		t.Fatalf("titles = %q / %q", probe.Title, probe.Subtitle)
	}
}

func TestEscDropsControlChars(t *testing.T) {
	if got, want := esc("a\x01b\x02<c>&\""), `ab&lt;c&gt;&amp;"`; got != want {
		t.Errorf("esc = %q, want %q", got, want)
	}
	if got, want := escAttr("a\x00b\"c<d>"), `ab&quot;c&lt;d&gt;`; got != want {
		t.Errorf("escAttr = %q, want %q", got, want)
	}
	if got, want := esc("tab\there\nnew\r"), "tab\there\nnew\r"; got != want {
		t.Errorf("esc dropped legal whitespace: %q", got)
	}
	if got, want := escAttr("tab\there\nnew\r"), "tab\there\nnew\r"; got != want {
		t.Errorf("escAttr dropped legal whitespace: %q", got)
	}
}
