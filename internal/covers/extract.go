package covers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"

	"gosopds/internal/bookmeta"
)

func openZip(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}

func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	for _, zf := range zr.File {
		if zf.Name == name {
			rc, err := zf.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("zip entry not found: %s", name)
}

func entryExists(zr *zip.Reader, name string) bool {
	for _, zf := range zr.File {
		if zf.Name == name {
			return true
		}
	}
	return false
}

func resolveEntry(zr *zip.Reader, prefix, href string) (string, error) {
	full := path.Join(prefix, href)
	if entryExists(zr, full) {
		return full, nil
	}
	if unq, err := url.QueryUnescape(full); err == nil && entryExists(zr, unq) {
		return unq, nil
	}
	return "", fmt.Errorf("zip entry not found: %s", full)
}

func fb2Cover(data []byte) ([]byte, error) {
	coverID, bodyID, binaries := scanFB2(data)
	id := coverID
	if id == "" {
		id = bodyID
	}
	if id == "" {
		return nil, nil
	}
	raw, ok := binaries[id]
	if !ok || raw == "" {
		return nil, nil
	}
	return b64Decode(raw)
}

type fb2Scan struct {
	stack    []string
	coverID  string
	bodyID   string
	inBinary bool
	binID    string
	buf      strings.Builder
	binaries map[string]string
}

func scanFB2(data []byte) (string, string, map[string]string) {
	s := &fb2Scan{binaries: map[string]string{}}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			s.start(t)
		case xml.CharData:
			if s.inBinary {
				s.buf.Write(t)
			}
		case xml.EndElement:
			s.end(t)
		}
	}
	return s.coverID, s.bodyID, s.binaries
}

func (s *fb2Scan) start(el xml.StartElement) {
	s.stack = append(s.stack, el.Name.Local)
	switch el.Name.Local {
	case "image":
		href := attr(el, "href", "")
		id := strings.TrimPrefix(href, "#")
		if id != "" && id != href {
			s.setImage(id)
		}
	case "binary":
		s.inBinary = true
		s.binID = attr(el, "id", "")
		s.buf.Reset()
	}
}

func (s *fb2Scan) setImage(id string) {
	inBody := false
	for _, n := range s.stack {
		if n == "body" {
			inBody = true
			break
		}
	}
	if inBody {
		if s.bodyID == "" {
			s.bodyID = id
		}
	} else if s.coverID == "" {
		s.coverID = id
	}
}

func (s *fb2Scan) end(el xml.EndElement) {
	if el.Name.Local == "binary" && s.inBinary {
		s.inBinary = false
		if s.binID != "" {
			s.binaries[s.binID] += s.buf.String()
		}
		s.buf.Reset()
	}
	if len(s.stack) > 0 {
		s.stack = s.stack[:len(s.stack)-1]
	}
}

func attr(el xml.StartElement, local, space string) string {
	for _, a := range el.Attr {
		if a.Name.Local == local && (space == "" || a.Name.Space == space) {
			return a.Value
		}
	}
	return ""
}

func b64Decode(s string) ([]byte, error) {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\n', '\r', '\t', ' ':
		default:
			b.WriteRune(r)
		}
	}
	return base64.StdEncoding.DecodeString(b.String())
}

type opfItem struct {
	ID         string
	Href       string
	MediaType  string
	Properties string
}

type opfRef struct {
	Type  string
	Title string
	Href  string
}

type opfDoc struct {
	items   []opfItem
	byID    map[string]opfItem
	byHref  map[string]opfItem
	coverID string
	guide   []opfRef
}

func parseOPF(data []byte) *opfDoc {
	d := &opfDoc{byID: map[string]opfItem{}, byHref: map[string]opfItem{}}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "item":
			it := opfItem{
				ID:         attr(se, "id", ""),
				Href:       attr(se, "href", ""),
				MediaType:  attr(se, "media-type", ""),
				Properties: attr(se, "properties", ""),
			}
			d.items = append(d.items, it)
			if it.ID != "" {
				d.byID[it.ID] = it
			}
			if it.Href != "" {
				d.byHref[it.Href] = it
			}
		case "meta":
			if attr(se, "name", "") == "cover" {
				d.coverID = attr(se, "content", "")
			}
		case "reference":
			d.guide = append(d.guide, opfRef{
				Type:  attr(se, "type", ""),
				Title: attr(se, "title", ""),
				Href:  attr(se, "href", ""),
			})
		}
	}
	return d
}

func (d *opfDoc) candidates() []opfItem {
	for _, it := range d.items {
		if strings.Contains(it.Properties, "cover-image") {
			return []opfItem{it}
		}
	}
	if d.coverID != "" {
		if it, ok := d.byID[d.coverID]; ok {
			return []opfItem{it}
		}
	}
	for _, r := range d.guide {
		if r.Type == "other.ms-coverimage-standard" && strings.EqualFold(r.Title, "Cover") {
			if it, ok := d.byHref[r.Href]; ok {
				return []opfItem{it}
			}
		}
	}
	for _, r := range d.guide {
		if r.Type == "other.ms-coverimage-standard" {
			if it, ok := d.byHref[r.Href]; ok {
				return []opfItem{it}
			}
		}
	}
	if it, ok := d.byID["cover"]; ok {
		return []opfItem{it}
	}
	return nil
}

func containerRootfile(zr *zip.Reader) (string, error) {
	data, err := readZipEntry(zr, "META-INF/container.xml")
	if err != nil {
		return "", err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "rootfile" && attr(se, "media-type", "") == "application/oebps-package+xml" {
			return attr(se, "full-path", ""), nil
		}
	}
	return "", fmt.Errorf("rootfile not found")
}

func firstImgSrc(data []byte) (string, bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "img" {
			if src := attr(se, "src", ""); src != "" {
				return src, true
			}
		}
	}
}

func imageTargets(zr *zip.Reader, prefix string, it opfItem) ([]string, bool) {
	if strings.HasPrefix(it.MediaType, "image/") {
		name, err := resolveEntry(zr, prefix, it.Href)
		if err != nil {
			return nil, false
		}
		return []string{name}, true
	}
	if it.MediaType == "application/xhtml+xml" {
		name, err := resolveEntry(zr, prefix, it.Href)
		if err != nil {
			return nil, false
		}
		xd, err := readZipEntry(zr, name)
		if err != nil {
			return nil, false
		}
		src, ok := firstImgSrc(xd)
		if !ok {
			return nil, false
		}
		return []string{path.Join(path.Dir(name), src)}, true
	}
	return nil, false
}

func epubCover(data []byte) ([]byte, error) {
	zr, err := openZip(data)
	if err != nil {
		return nil, nil
	}
	rootPath, err := containerRootfile(zr)
	if err != nil {
		return nil, nil
	}
	opfData, err := readZipEntry(zr, rootPath)
	if err != nil {
		return nil, nil
	}
	doc := parseOPF(opfData)
	prefix := path.Dir(rootPath)
	if prefix == "." || prefix == "/" {
		prefix = ""
	}
	for _, it := range doc.candidates() {
		targets, ok := imageTargets(zr, prefix, it)
		if !ok {
			continue
		}
		for _, name := range targets {
			b, err := readZipEntry(zr, name)
			if err != nil || len(b) == 0 {
				continue
			}
			return b, nil
		}
	}
	return nil, nil
}

func mobiCover(data []byte) ([]byte, error) {
	mf, err := bookmeta.OpenMobi(data)
	if err != nil {
		return nil, nil
	}
	c, err := mf.Cover()
	if err != nil {
		return nil, nil
	}
	return c, nil
}
