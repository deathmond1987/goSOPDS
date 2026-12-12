package bookmeta

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	StripSymbols    = " »«'\"&\n-.#\\`"
	AnnotationStrip = " '\\&\n-.#`'"

	epubMIME = "application/epub+zip"
	opfMIME  = "application/oebps-package+xml"
)

var ErrUnsupported = errors.New("unsupported file type")

type Author struct {
	Name string
}

type SeriesInfo struct {
	Title string
	Index string
}

type Meta struct {
	Name         string
	Title        string
	Description  string
	Authors      []Author
	Tags         []string
	Series       *SeriesInfo
	LanguageCode string
	DocDate      string
	Format       string
}

type Normalized struct {
	Title       string
	Annotation  string
	DocDate     string
	Lang        string
	Authors     []string
	Genres      []string
	SeriesTitle string
	SeriesIndex int
	HasSeries   bool
}

func SplitExt(name string) (string, string) {
	i := strings.LastIndex(name, ".")
	if i <= 0 {
		return name, ""
	}
	return name[:i], name[i:]
}

func extFormat(filename string) string {
	_, e := SplitExt(filename)
	return strings.ToLower(strings.TrimPrefix(e, "."))
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func toStr(b []byte) (string, error) {
	if !utf8.Valid(b) {
		return "", errors.New("invalid utf-8")
	}
	return string(b), nil
}

func Normalize(m *Meta, fullang map[string]string) Normalized {
	base, _ := SplitExt(m.Name)
	title := strings.Trim(m.Title, StripSymbols)
	if title == "" {
		title = base
	}
	lang := strings.Trim(m.LanguageCode, StripSymbols)
	if fullang != nil {
		if full, ok := fullang[strings.ToUpper(lang)]; ok {
			lang = full
		}
	}
	var authors []string
	for _, a := range m.Authors {
		name := strings.Trim(a.Name, StripSymbols)
		if name == "" {
			continue
		}
		if !strings.Contains(name, ",") {
			if parts := strings.Fields(name); len(parts) > 1 {
				name = parts[len(parts)-1] + " " + strings.Join(parts[:len(parts)-1], " ")
			}
		}
		authors = append(authors, name)
	}
	var genres []string
	for _, g := range m.Tags {
		g = strings.Trim(strings.ToLower(g), StripSymbols)
		if g != "" {
			genres = append(genres, g)
		}
	}
	n := Normalized{
		Title:      title,
		Annotation: strings.Trim(m.Description, AnnotationStrip),
		DocDate:    m.DocDate,
		Lang:       lang,
		Authors:    authors,
		Genres:     genres,
	}
	if m.Series != nil {
		n.HasSeries = true
		n.SeriesTitle = m.Series.Title
		idx := m.Series.Index
		if idx == "" {
			idx = "0"
		}
		if allDigits(idx) {
			v, _ := strconv.Atoi(idx)
			n.SeriesIndex = v
		}
	}
	return n
}

func Parse(data []byte, filename string) (*Meta, error) {
	_, ext := SplitExt(filename)
	e := strings.ToLower(ext)
	switch e {
	case ".fb2":
		return parseFB2(data, filename)
	case ".epub":
		return parseEPUB(data, filename)
	case ".mobi":
		return parseMOBI(data, filename)
	case ".pdf", ".djvu", ".doc", ".docx", ".rtf", ".txt":
		return &Meta{Name: filename, Title: filename, Format: e[1:]}, nil
	case ".xml":
		if xmlRootTag(data) == "FictionBook" {
			return parseFB2(data, filename)
		}
	case ".zip":
		if inner, ok := fb2ZipEntry(data); ok {
			return parseFB2(inner, filename)
		}
		if isEPUBFile(data) {
			return parseEPUB(data, filename)
		}
	default:
		if hasMobiMagic(data) {
			return parseMOBI(data, filename)
		}
	}
	return nil, fmt.Errorf("file type %q is not supported", e)
}

func xmlRootTag(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name.Local
		}
	}
}

func hasMobiMagic(data []byte) bool {
	return len(data) >= 68 && string(data[60:68]) == "BOOKMOBI"
}

func fb2ZipEntry(data []byte) ([]byte, bool) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) != 1 {
		return nil, false
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	inner, err := io.ReadAll(rc)
	if err != nil {
		return nil, false
	}
	return inner, xmlRootTag(inner) == "FictionBook"
}

func isEPUBFile(data []byte) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, zf := range zr.File {
		if zf.Name != "mimetype" {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return false
		}
		defer rc.Close()
		buf := make([]byte, 30)
		n, _ := io.ReadFull(rc, buf)
		return strings.TrimRight(string(buf[:n]), "\n\r") == epubMIME
	}
	return false
}
