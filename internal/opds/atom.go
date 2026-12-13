package opds

import (
	"strings"
)

type Link struct {
	Rel   string
	Href  string
	Type  string
	Title string
}

type AuthorLink struct {
	Name  string
	Href  string
	Title string
}

type Entry struct {
	ID          string
	Title       string
	Updated     string
	Alternate   string
	Links       []Link
	Content     string
	ContentType string
	Authors     []AuthorLink
	Categories  []string
	NoLinks     bool
}

type Feed struct {
	ID         string
	Title      string
	Subtitle   string
	Icon       string
	Self       string
	Start      string
	Prev       string
	Next       string
	SearchNav  string
	SearchTmpl string
	Updated    string
	Entries    []Entry
}

const (
	navLinkType      = "application/atom+xml;profile=opds-catalog;kind=navigation"
	feedLinkType     = "application/atom+xml;profile=opds-catalog"
	atomLinkType     = "application/atom+xml"
	relSelf          = "self"
	relStart         = "start"
	relPrev          = "prev"
	relNext          = "next"
	relSearch        = "search"
	relAlternate     = "alternate"
	relSubsection    = "subsection"
	relRelated       = "related"
	relImage         = "http://opds-spec.org/image"
	relThumbnail     = "http://opds-spec.org/thumbnail"
	relAcqOpenAccess = "http://opds-spec.org/acquisition/open-access"
)

const xmlHeader = "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n"

func (f Feed) Render() []byte {
	var b strings.Builder
	b.WriteString(xmlHeader)
	b.WriteString("<feed xmlns=\"http://www.w3.org/2005/Atom\" xmlns:dcterms=\"http://purl.org/dc/terms\">\n")
	textElem(&b, "id", f.ID)
	if f.Icon != "" {
		textElem(&b, "icon", f.Icon)
	}
	if f.Self != "" {
		linkElem(&b, f.Self, relSelf, navLinkType, "")
	}
	if f.Start != "" {
		linkElem(&b, f.Start, relStart, navLinkType, "")
	}
	textElem(&b, "title", f.Title)
	if f.Subtitle != "" {
		textElem(&b, "subtitle", f.Subtitle)
	}
	textElem(&b, "updated", f.Updated)
	if f.Prev != "" {
		linkElem(&b, f.Prev, relPrev, feedLinkType, "Previous Page")
	}
	if f.Next != "" {
		linkElem(&b, f.Next, relNext, feedLinkType, "Next Page")
	}
	if f.SearchNav != "" {
		linkElem(&b, f.SearchNav, relSearch, navLinkType, "")
	}
	if f.SearchTmpl != "" {
		linkElem(&b, f.SearchTmpl, relSearch, atomLinkType, "")
	}
	for _, e := range f.Entries {
		e.render(&b)
	}
	b.WriteString("</feed>\n")
	return []byte(b.String())
}

func (e Entry) render(b *strings.Builder) {
	b.WriteString("<entry>\n")
	textElem(b, "id", e.ID)
	textElem(b, "title", e.Title)
	if !e.NoLinks && e.Alternate != "" {
		linkElem(b, e.Alternate, relAlternate, "", "")
	}
	if !e.NoLinks {
		for _, l := range e.Links {
			linkElem(b, l.Href, l.Rel, l.Type, l.Title)
		}
	}
	if e.Updated != "" {
		textElem(b, "updated", e.Updated)
	}
	if e.Content != "" {
		attrElem(b, "content", [][2]string{{"type", e.ContentType}}, e.Content)
	}
	for _, a := range e.Authors {
		b.WriteString("<author>\n")
		textElem(b, "name", a.Name)
		b.WriteString("</author>\n")
		linkElem(b, a.Href, relRelated, feedLinkType, a.Title)
	}
	for _, c := range e.Categories {
		attrElem(b, "category", [][2]string{{"term", c}, {"label", c}}, "")
	}
	b.WriteString("</entry>\n")
}

func textElem(b *strings.Builder, name, text string) {
	b.WriteString("<" + name + ">" + esc(text) + "</" + name + ">\n")
}

func linkElem(b *strings.Builder, href, rel, typ, title string) {
	attrs := [][2]string{{"rel", rel}, {"href", href}}
	if typ != "" {
		attrs = append(attrs, [2]string{"type", typ})
	}
	if title != "" {
		attrs = append(attrs, [2]string{"title", title})
	}
	attrElem(b, "link", attrs, "")
}

func attrElem(b *strings.Builder, name string, attrs [][2]string, text string) {
	b.WriteString("<" + name)
	for _, a := range attrs {
		b.WriteString(" " + a[0] + "=\"" + escAttr(a[1]) + "\"")
	}
	if text == "" {
		b.WriteString("/>\n")
		return
	}
	b.WriteString(">" + esc(text) + "</" + name + ">\n")
}

func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			if isXMLForbidden(r) {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func escAttr(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			if isXMLForbidden(r) {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isXMLForbidden(r rune) bool {
	return r < 0x20 && r != '\t' && r != '\n' && r != '\r'
}
