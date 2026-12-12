package opds

import (
	"encoding/xml"
	"strings"
	"testing"
)

func fbNodeOf(t *testing.T, local string, attrs ...xml.Attr) *fbNode {
	t.Helper()
	return &fbNode{name: xml.Name{Local: local}, attrs: attrs}
}

func TestImageDataURI(t *testing.T) {
	bins := map[string]fbBinary{
		"img1": {ct: "image/png", data: "AAAA"},
		"img2": {data: "BBBB"},
		"img3": {ct: "image/gif"},
	}
	n := fbNodeOf(t, "image", xml.Attr{Name: xml.Name{Local: "href"}, Value: "#img1"})
	if got := imageDataURI(n, bins); got != "data:image/png;base64,AAAA" {
		t.Errorf("imageDataURI = %q", got)
	}
	n = fbNodeOf(t, "image", xml.Attr{Name: xml.Name{Local: "href"}, Value: "#img2"})
	if got := imageDataURI(n, bins); got != "data:image/jpeg;base64,BBBB" {
		t.Errorf("default content type = %q", got)
	}
	n = fbNodeOf(t, "image", xml.Attr{Name: xml.Name{Local: "href"}, Value: "#img3"})
	if got := imageDataURI(n, bins); got != "" {
		t.Errorf("empty binary = %q", got)
	}
	n = fbNodeOf(t, "image", xml.Attr{Name: xml.Name{Local: "href"}, Value: "#missing"})
	if got := imageDataURI(n, bins); got != "" {
		t.Errorf("unknown binary = %q", got)
	}
	n = fbNodeOf(t, "image", xml.Attr{Name: xml.Name{Local: "href"}, Value: "http://x/y.jpg"})
	if got := imageDataURI(n, bins); got != "" {
		t.Errorf("external href = %q", got)
	}
	n = fbNodeOf(t, "image")
	if got := imageDataURI(n, bins); got != "" {
		t.Errorf("no href = %q", got)
	}
}

func TestWriteTable(t *testing.T) {
	table := fbNodeOf(t, "table")
	tr := fbNodeOf(t, "tr")
	th := fbNodeOf(t, "th")
	th.text.WriteString("Header")
	td := fbNodeOf(t, "td")
	td.text.WriteString("Cell & <b>")
	strong := fbNodeOf(t, "strong")
	strong.text.WriteString("bold")
	td.children = append(td.children, strong)
	tr.children = append(tr.children, th, td, fbNodeOf(t, "caption"))
	table.children = append(table.children, tr, fbNodeOf(t, "tbody"))

	var out strings.Builder
	writeTable(&out, table, nil)
	got := out.String()
	for _, want := range []string{"<table>", "<th>Header</th>", "<td>Cell &amp; &lt;b&gt;<strong>bold</strong></td>", "</table>"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "caption") {
		t.Errorf("non td/th children must be skipped:\n%s", got)
	}
}

func TestFB2ToHTMLRichBody(t *testing.T) {
	data := []byte(`<FictionBook xmlns="urn:x">
<description><title-info><book-title>Book</book-title><author>
<first-name>Ivan</first-name><last-name>Petrov</last-name></author>
<genre>sf</genre><annotation><p>Ann</p></annotation></title-info>
<document-info><date value="2020-01-02"/></document-info></description>
<body>
<section><title><p>Sec</p></title>
<p>Text with <em>em</em> and <a href="/l">link</a> and <image href="#img1"/> inline.</p>
<image href="#img1"/>
<image href="#missing"/>
<empty-line/>
<pubdate>2021</pubdate>
<subtitle>Sub</subtitle>
<epigraph><p>Epi</p></epigraph>
<cite><p>Cite</p></cite>
<poem><stanza><v>Verse</v></stanza></poem>
<table><tr><th>H</th></tr><tr><td>D</td></tr></table>
<text-author>Author</text-author>
<unknown-el><p>Nested</p></unknown-el>
</section>
</body>
<binary id="img1" content-type="image/png">AAAA</binary>
</FictionBook>`)
	out, err := fb2ToHTML(data, "T & <b>")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"<title>T &amp; &lt;b&gt;</title>",
		"<h1>Book</h1>",
		"<p class=\"author\">Ivan Petrov</p>",
		"<p class=\"genre\">sf</p>",
		"<div class=\"annotation\">\n<p>Ann</p>",
		"<p class=\"date\">2020-01-02</p>",
		"<h2>Sec</h2>",
		"<em>em</em>",
		"<a href=\"/l\">link</a>",
		"<img src=\"data:image/png;base64,AAAA\" alt=\"\">",
		"<p><img src=\"data:image/png;base64,AAAA\" alt=\"\"></p>",
		"<br>",
		"<p class=\"subtitle\">Sub</p>",
		"<blockquote class=\"epigraph\">",
		"<blockquote>",
		"<div class=\"poem\">",
		"<span class=\"v\">Verse</span>",
		"<table>",
		"<th>H</th>",
		"<td>D</td>",
		"<p>Nested</p>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q", want)
		}
	}
	if strings.Contains(got, "text-author") || strings.Contains(got, "Author</") {
		t.Errorf("text-author must be dropped:\n%s", got)
	}
	if strings.Contains(got, "missing") {
		t.Errorf("unknown binary image must be dropped")
	}
}
