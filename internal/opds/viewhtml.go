package opds

import (
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"os"
	"strings"

	"gosopds/internal/charset"
)

func (s *Server) handleViewHTML(w http.ResponseWriter, r *http.Request) {
	uid, err := uidFromPath(r.URL.Path, "/opds/view_html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	b, ok := s.getBook(uid)
	if !ok || b.Ext != "fb2" {
		http.NotFound(w, r)
		return
	}
	srcPath, isTemp, err := s.resolveSourceFile(b)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if isTemp {
		defer os.Remove(srcPath)
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	page, err := fb2ToHTML(data, b.Title)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(page)
}

type fbNode struct {
	name     xml.Name
	attrs    []xml.Attr
	text     strings.Builder
	children []*fbNode
}

func parseFB2Tree(data []byte) (*fbNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var root *fbNode
	var stack []*fbNode
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &fbNode{name: t.Name, attrs: t.Attr}
			if len(stack) == 0 {
				root = n
			} else {
				last := stack[len(stack)-1]
				last.children = append(last.children, n)
			}
			stack = append(stack, n)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, io.ErrUnexpectedEOF
	}
	return root, nil
}

func attrVal(n *fbNode, local string) string {
	for _, a := range n.attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func kid(n *fbNode, local string) *fbNode {
	for _, c := range n.children {
		if c.name.Local == local {
			return c
		}
	}
	return nil
}

func kids(n *fbNode, local string) []*fbNode {
	var out []*fbNode
	for _, c := range n.children {
		if c.name.Local == local {
			out = append(out, c)
		}
	}
	return out
}

type fbBinary struct {
	ct   string
	data string
}

func fb2Binaries(root *fbNode) map[string]fbBinary {
	out := map[string]fbBinary{}
	var walk func(n *fbNode)
	walk = func(n *fbNode) {
		if n.name.Local == "binary" {
			id := attrVal(n, "id")
			if id != "" {
				out[id] = fbBinary{ct: attrVal(n, "content-type"), data: strings.Join(strings.Fields(n.text.String()), "")}
			}
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return out
}

func imageDataURI(n *fbNode, bins map[string]fbBinary) string {
	href := attrVal(n, "href")
	if !strings.HasPrefix(href, "#") {
		return ""
	}
	b, ok := bins[strings.TrimPrefix(href, "#")]
	if !ok || b.data == "" {
		return ""
	}
	ct := b.ct
	if ct == "" {
		ct = "image/jpeg"
	}
	ct = sanitizeContentType(ct)
	return html.EscapeString("data:" + ct + ";base64," + b.data)
}

const ctTokenChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!#$%&'*+-.^_`|~/"

func sanitizeContentType(ct string) string {
	for i := 0; i < len(ct); i++ {
		c := ct[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(ctTokenChars, c) < 0 {
			return "image/jpeg"
		}
	}
	if ct == "" {
		return "image/jpeg"
	}
	return ct
}

func safeLinkHref(href string) (string, bool) {
	h := strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7f {
			return -1
		}
		return r
	}, href)
	if h == "" {
		return "", false
	}
	switch h[0] {
	case '#', '/', '?':
		return h, true
	}
	if i := strings.IndexByte(h, ':'); i > 0 {
		switch strings.ToLower(h[:i]) {
		case "http", "https", "mailto":
			return h, true
		}
		return "", false
	}
	return h, true
}

const viewCSS = `body{background:#16161d;color:#dcdcdc;font-family:Georgia,'Times New Roman',serif;max-width:46em;margin:0 auto;padding:1.5em 1em;line-height:1.55}
h1{color:#f2f2f2;font-size:1.7em;margin-bottom:.2em}
h2{color:#e8e8e8;font-size:1.25em;margin-top:1.4em}
.author{color:#a8a8b8;font-style:italic;margin:.2em 0}
.genre,.date{color:#8888a0;font-size:.9em}
.annotation{color:#b0b0c0;border-left:3px solid #444;padding-left:1em;margin:1em 0}
.subtitle{color:#a8a8b8;font-style:italic}
.poem .v{display:block}
.epigraph{color:#a8a8b8;border-left:3px solid #555;margin-left:0;padding-left:1em;font-style:italic}
table{border-collapse:collapse;margin:1em 0}
td,th{border:1px solid #555;padding:.3em .6em}
th{background:#22222c}
img{max-width:100%;height:auto}
a{color:#82aaff}
.fb2-desc{margin-bottom:2em;border-bottom:1px solid #333;padding-bottom:1em}`

func fb2ToHTML(data []byte, bookTitle string) ([]byte, error) {
	root, err := parseFB2Tree(charset.ToUTF8(data))
	if err != nil {
		return nil, err
	}
	bins := fb2Binaries(root)
	var out strings.Builder
	out.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\">\n")
	out.WriteString("<title>" + html.EscapeString(bookTitle) + "</title>\n")
	out.WriteString("<style>" + viewCSS + "</style>\n")
	out.WriteString("</head><body>\n")
	if desc := kid(root, "description"); desc != nil {
		writeDescription(&out, desc)
	}
	if body := kid(root, "body"); body != nil {
		for _, c := range body.children {
			writeNode(&out, c, bins)
		}
	}
	out.WriteString("</body></html>\n")
	return []byte(out.String()), nil
}

func writeDescription(out *strings.Builder, desc *fbNode) {
	ti := kid(desc, "title-info")
	if ti == nil {
		return
	}
	out.WriteString("<div class=\"fb2-desc\">\n")
	if bt := kid(ti, "book-title"); bt != nil {
		out.WriteString("<h1>" + html.EscapeString(strings.TrimSpace(bt.text.String())) + "</h1>\n")
	}
	for _, a := range kids(ti, "author") {
		var parts []string
		for _, part := range []string{"first-name", "middle-name", "last-name"} {
			if p := kid(a, part); p != nil {
				if v := strings.TrimSpace(p.text.String()); v != "" {
					parts = append(parts, v)
				}
			}
		}
		if len(parts) > 0 {
			out.WriteString("<p class=\"author\">" + html.EscapeString(strings.Join(parts, " ")) + "</p>\n")
		}
	}
	if g := kid(ti, "genre"); g != nil {
		out.WriteString("<p class=\"genre\">" + html.EscapeString(strings.TrimSpace(g.text.String())) + "</p>\n")
	}
	if ann := kid(ti, "annotation"); ann != nil {
		out.WriteString("<div class=\"annotation\">\n")
		for _, p := range kids(ann, "p") {
			out.WriteString("<p>")
			writeInline(out, p, nil)
			out.WriteString("</p>\n")
		}
		out.WriteString("</div>\n")
	}
	if di := kid(desc, "document-info"); di != nil {
		if d := kid(di, "date"); d != nil {
			v := attrVal(d, "value")
			if v == "" {
				v = strings.TrimSpace(d.text.String())
			}
			if v != "" {
				out.WriteString("<p class=\"date\">" + html.EscapeString(v) + "</p>\n")
			}
		}
	}
	out.WriteString("</div>\n")
}

func writeInline(out *strings.Builder, n *fbNode, bins map[string]fbBinary) {
	if n.text.Len() > 0 {
		out.WriteString(html.EscapeString(n.text.String()))
	}
	for _, c := range n.children {
		switch c.name.Local {
		case "strong":
			out.WriteString("<strong>")
			writeInline(out, c, bins)
			out.WriteString("</strong>")
		case "em":
			out.WriteString("<em>")
			writeInline(out, c, bins)
			out.WriteString("</em>")
		case "style":
			writeInline(out, c, bins)
		case "a":
			if href, ok := safeLinkHref(attrVal(c, "href")); ok {
				out.WriteString("<a href=\"" + html.EscapeString(href) + "\">")
				writeInline(out, c, bins)
				out.WriteString("</a>")
			} else {
				writeInline(out, c, bins)
			}
		case "image":
			if u := imageDataURI(c, bins); u != "" {
				out.WriteString("<img src=\"" + u + "\" alt=\"\">")
			}
		default:
			writeInline(out, c, bins)
		}
	}
}

func writeNode(out *strings.Builder, n *fbNode, bins map[string]fbBinary) {
	switch n.name.Local {
	case "section":
		out.WriteString("<section>\n")
		if t := kid(n, "title"); t != nil {
			out.WriteString("<h2>")
			pts := kids(t, "p")
			if len(pts) > 0 {
				for _, p := range pts {
					writeInline(out, p, bins)
				}
			} else {
				writeInline(out, t, bins)
			}
			out.WriteString("</h2>\n")
		}
		for _, c := range n.children {
			if c.name.Local == "title" {
				continue
			}
			writeNode(out, c, bins)
		}
		out.WriteString("</section>\n")
	case "p":
		out.WriteString("<p>")
		writeInline(out, n, bins)
		out.WriteString("</p>\n")
	case "poem", "stanza":
		out.WriteString("<div class=\"" + n.name.Local + "\">\n")
		for _, c := range n.children {
			writeNode(out, c, bins)
		}
		out.WriteString("</div>\n")
	case "v":
		out.WriteString("<span class=\"v\">")
		writeInline(out, n, bins)
		out.WriteString("</span><br>\n")
	case "cite", "epigraph":
		cls := ""
		if n.name.Local == "epigraph" {
			cls = " class=\"epigraph\""
		}
		out.WriteString("<blockquote" + cls + ">\n")
		for _, c := range n.children {
			writeNode(out, c, bins)
		}
		out.WriteString("</blockquote>\n")
	case "table":
		writeTable(out, n, bins)
	case "image":
		if u := imageDataURI(n, bins); u != "" {
			out.WriteString("<p><img src=\"" + u + "\" alt=\"\"></p>\n")
		}
	case "empty-line":
		out.WriteString("<br>\n")
	case "date", "subtitle":
		out.WriteString("<p class=\"" + n.name.Local + "\">")
		writeInline(out, n, bins)
		out.WriteString("</p>\n")
	case "text-author":
	default:
		for _, c := range n.children {
			writeNode(out, c, bins)
		}
	}
}

func writeTable(out *strings.Builder, n *fbNode, bins map[string]fbBinary) {
	out.WriteString("<table>\n")
	for _, tr := range kids(n, "tr") {
		out.WriteString("<tr>")
		for _, td := range tr.children {
			switch td.name.Local {
			case "td":
				out.WriteString("<td>")
				writeInline(out, td, bins)
				out.WriteString("</td>")
			case "th":
				out.WriteString("<th>")
				writeInline(out, td, bins)
				out.WriteString("</th>")
			}
		}
		out.WriteString("</tr>\n")
	}
	out.WriteString("</table>\n")
}
