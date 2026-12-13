package opds

import (
	"bytes"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net/http"
	"os"
	"strconv"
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
	if !ok || b.Avail == 0 || b.Ext != "fb2" {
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

const maxFB2TreeDepth = 200

func treeDepth(root *fbNode) int {
	type frame struct {
		n     *fbNode
		depth int
	}
	deep := 0
	stack := []frame{{n: root, depth: 1}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.n == nil {
			continue
		}
		if f.depth > deep {
			deep = f.depth
			if deep > maxFB2TreeDepth {
				return deep
			}
		}
		for _, c := range f.n.children {
			stack = append(stack, frame{n: c, depth: f.depth + 1})
		}
	}
	return deep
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
.fb2-desc{margin-bottom:2em;border-bottom:1px solid #333;padding-bottom:1em;overflow:hidden}
img.cover{float:right;width:11em;max-width:45%;margin:0 0 1em 1.2em;border-radius:6px;box-shadow:0 4px 16px rgba(0,0,0,.5)}
.toolbar{position:sticky;top:0;z-index:10;display:flex;gap:.5em;align-items:center;background:#1e1e28ee;backdrop-filter:blur(4px);border:1px solid #333;border-radius:8px;padding:.4em .7em;margin-bottom:1.5em;font-family:system-ui,sans-serif;font-size:.85em}
.toolbar a,.toolbar button{color:#dcdcdc;background:#2a2a38;border:1px solid #444;border-radius:6px;padding:.25em .7em;cursor:pointer;text-decoration:none;font:inherit}
.toolbar a:hover,.toolbar button:hover{border-color:#82aaff;color:#82aaff}
.toolbar .grow{flex:1}
.toc{background:#1c1c26;border:1px solid #333;border-radius:8px;padding:1em 1.4em;margin-bottom:2em;font-family:system-ui,sans-serif}
.toc h2{margin-top:0}
.toc ul{list-style:none;margin:0;padding-left:1.1em}
.toc>ul{padding-left:0}
.toc li{margin:.25em 0}
.toc a{color:#9ab8e8;text-decoration:none}
.toc a:hover{text-decoration:underline}
.top-link{display:block;text-align:center;margin:2em 0 1em;color:#8888a0;text-decoration:none;font-family:system-ui,sans-serif;font-size:.9em}
.top-link:hover{color:#82aaff}`

type tocEntry struct {
	id    string
	title string
	depth int
}

func fb2ToHTML(data []byte, bookTitle string) ([]byte, error) {
	root, err := parseFB2Tree(charset.ToUTF8(data))
	if err != nil {
		return nil, err
	}
	if treeDepth(root) > maxFB2TreeDepth {
		return nil, errors.New("fb2 tree too deep")
	}
	bins := fb2Binaries(root)
	var body strings.Builder
	var toc []tocEntry
	secNum := 0
	if bodyNode := kid(root, "body"); bodyNode != nil {
		for _, c := range bodyNode.children {
			writeNode(&body, c, bins, &secNum, &toc, 0)
		}
	}
	var out strings.Builder
	out.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\">\n")
	out.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	out.WriteString("<title>" + html.EscapeString(bookTitle) + "</title>\n")
	out.WriteString("<style>" + viewCSS + "</style>\n")
	out.WriteString("</head><body id=\"top\">\n")
	out.WriteString("<div class=\"toolbar\">\n")
	out.WriteString("<a href=\"#toc\">☰ Содержание</a>\n")
	out.WriteString("<button onclick=\"chFont(-1)\" title=\"Уменьшить шрифт\">A−</button>\n")
	out.WriteString("<button onclick=\"chFont(1)\" title=\"Увеличить шрифт\">A+</button>\n")
	out.WriteString("<span class=\"grow\"></span>\n")
	out.WriteString("<a href=\"#top\" title=\"Наверх\">↑</a>\n")
	out.WriteString("</div>\n")
	if desc := kid(root, "description"); desc != nil {
		writeDescription(&out, desc, bins)
	}
	if len(toc) > 1 {
		out.WriteString("<nav class=\"toc\" id=\"toc\"><h2>Содержание</h2><ul>")
		writeTOC(&out, toc, 0)
		out.WriteString("</ul></nav>\n")
	}
	out.WriteString(body.String())
	out.WriteString("<a class=\"top-link\" href=\"#top\">↑ Наверх</a>\n")
	out.WriteString("<script>function chFont(d){var b=document.body,s=parseFloat(getComputedStyle(b).fontSize);s=Math.min(30,Math.max(11,s+d));b.style.fontSize=s+'px';try{localStorage.setItem('fb2font',s)}catch(e){}}</script>\n")
	out.WriteString("<script>try{var f=parseFloat(localStorage.getItem('fb2font'));if(f>=11&&f<=30)document.body.style.fontSize=f+'px'}catch(e){}</script>\n")
	out.WriteString("</body></html>\n")
	return []byte(out.String()), nil
}

func writeTOC(out *strings.Builder, toc []tocEntry, depth int) {
	out.WriteString("<ul>")
	for _, e := range toc {
		if e.depth != depth {
			continue
		}
		out.WriteString("<li><a href=\"#" + e.id + "\">" + html.EscapeString(e.title) + "</a></li>")
	}
	for _, e := range toc {
		if e.depth == depth {
			writeTOC(out, toc, depth+1)
			break
		}
	}
	out.WriteString("</ul>")
}

func nodeText(n *fbNode) string {
	var sb strings.Builder
	var walk func(*fbNode)
	walk = func(n *fbNode) {
		sb.WriteString(n.text.String())
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(sb.String())
}

func writeDescription(out *strings.Builder, desc *fbNode, bins map[string]fbBinary) {
	ti := kid(desc, "title-info")
	if ti == nil {
		return
	}
	out.WriteString("<div class=\"fb2-desc\">\n")
	if cp := kid(ti, "coverpage"); cp != nil {
		if img := kid(cp, "image"); img != nil {
			if u := imageDataURI(img, bins); u != "" {
				out.WriteString("<img class=\"cover\" src=\"" + u + "\" alt=\"Обложка\">\n")
			}
		}
	}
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

func writeNode(out *strings.Builder, n *fbNode, bins map[string]fbBinary, secNum *int, toc *[]tocEntry, depth int) {
	switch n.name.Local {
	case "section":
		*secNum++
		id := "sec" + strconv.Itoa(*secNum)
		titleText := ""
		if t := kid(n, "title"); t != nil {
			titleText = nodeText(t)
		}
		if titleText != "" {
			*toc = append(*toc, tocEntry{id: id, title: titleText, depth: depth})
		}
		out.WriteString("<section id=\"" + id + "\">\n")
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
			writeNode(out, c, bins, secNum, toc, depth+1)
		}
		out.WriteString("</section>\n")
	case "p":
		out.WriteString("<p>")
		writeInline(out, n, bins)
		out.WriteString("</p>\n")
	case "poem", "stanza":
		out.WriteString("<div class=\"" + n.name.Local + "\">\n")
		for _, c := range n.children {
			writeNode(out, c, bins, secNum, toc, depth)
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
			writeNode(out, c, bins, secNum, toc, depth)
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
			writeNode(out, c, bins, secNum, toc, depth)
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
