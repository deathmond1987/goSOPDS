package opds

import (
	"strings"
	"testing"
)

const xssFB2Header = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.org/xml/fictionbook" xmlns:xlink="http://www.w3.org/1999/xlink">`

func TestViewHTMLBlocksUnsafeLinkSchemes(t *testing.T) {
	fb2 := xssFB2Header + `
<description><title-info><book-title>Тест</book-title></title-info></description>
<body>
<section><title><p>Глава</p></title>
<p><A xlink:href="javascript:alert(1)">клик</A></p>
<p><a xlink:href="JaVaScRiPt:alert(2)">клик2</a></p>
<p><a xlink:href="java&#9;script:alert(3)">клик3</a></p>
<p><a xlink:href="  javascript:alert(4)">клик4</a></p>
<p><a xlink:href="data:text/html,x">клик5</a></p>
<p><a xlink:href="vbscript:msgbox(6)">клик6</a></p>
<p><a xlink:href="https://example.org/book">ссылка</a> <a xlink:href="mailto:a@b.c">почта</a> <a xlink:href="#sec1">глава</a></p>
</section>
<section id="sec1"><title><p>Цель</p></title><p>Текст</p></section>
</body></FictionBook>`
	page, err := fb2ToHTML([]byte(fb2), "Тест")
	if err != nil {
		t.Fatal(err)
	}
	body := string(page)
	lower := strings.ToLower(body)
	for _, bad := range []string{"javascript:", "vbscript:", "data:text/html"} {
		if strings.Contains(lower, bad) {
			t.Errorf("unsafe scheme %q leaked into output", bad)
		}
	}
	for _, want := range []string{
		`<a href="https://example.org/book">ссылка</a>`,
		`<a href="mailto:a@b.c">почта</a>`,
		`клик`,
		`клик6`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if !strings.Contains(body, `<a href="#sec1">глава</a>`) {
		t.Error("fragment link must stay clickable")
	}
}

func TestViewHMLEsanitizesBinaryContentType(t *testing.T) {
	fb2 := xssFB2Header + `
<description><title-info><book-title>Тест</book-title></title-info></description>
<body>
<section><title><p>Глава</p></title>
<p><image xlink:href="#bad"/></p>
<p><image xlink:href="#ok"/></p>
</section>
</body>
<binary content-type="image/jpeg&quot; onerror=&quot;alert(1)" id="bad">QUJDRA==</binary>
<binary content-type="image/png" id="ok">REVG</binary>
</FictionBook>`
	page, err := fb2ToHTML([]byte(fb2), "Тест")
	if err != nil {
		t.Fatal(err)
	}
	body := string(page)
	if strings.Contains(body, "onerror=") || strings.Contains(body, "alert(1)") {
		t.Errorf("attribute breakout leaked into output: %s", body)
	}
	for _, want := range []string{
		`<img src="data:image/jpeg;base64,QUJDRA==" alt="">`,
		`<img src="data:image/png;base64,REVG" alt="">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestSafeLinkHref(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"https://example.org/a?b=1&c=2", true},
		{"http://example.org", true},
		{"mailto:a@b.c", true},
		{"#sec1", true},
		{"/opds/v2/books/", true},
		{"chapter.html", true},
		{"", false},
		{"   ", false},
		{"javascript:alert(1)", false},
		{"JaVaScRiPt:alert(1)", false},
		{"  javascript:alert(1)", false},
		{"java\tscript:alert(1)", false},
		{"java\nscript:alert(1)", false},
		{"data:text/html,x", false},
		{"vbscript:msgbox(1)", false},
		{"file:///etc/passwd", false},
	}
	for _, c := range cases {
		got, ok := safeLinkHref(c.in)
		if ok != c.want {
			t.Errorf("safeLinkHref(%q) ok = %v, want %v", c.in, ok, c.want)
		}
		if ok && strings.ContainsAny(got, "\n\r\t") {
			t.Errorf("safeLinkHref(%q) = %q keeps control chars", c.in, got)
		}
	}
}

func TestSanitizeContentType(t *testing.T) {
	cases := map[string]string{
		"":                              "image/jpeg",
		"image/jpeg":                    "image/jpeg",
		"image/svg+xml":                 "image/svg+xml",
		"image/png":                     "image/png",
		"image/png;charset=x":           "image/jpeg",
		`image/jpeg" onerror="alert(1)`: "image/jpeg",
		"image/jpeg\n":                  "image/jpeg",
		"text/html":                     "text/html",
	}
	for ct, want := range cases {
		if got := sanitizeContentType(ct); got != want {
			t.Errorf("sanitizeContentType(%q) = %q, want %q", ct, got, want)
		}
	}
}
