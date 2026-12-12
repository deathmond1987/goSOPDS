package testcorpus

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Format string

const (
	FB2  Format = "fb2"
	EPUB Format = "epub"
	ZIP  Format = "zip"
	INPX Format = "inpx"
	BAD  Format = "bad"
)

const coverJPEGb64 = "/9j/2wCEAAYEBQYFBAYGBQYHBwYIChAKCgkJChQODwwQFxQYGBcUFhYaHSUfGhsjHBYWICwgIyYnKSopGR8tMC0oMCUoKSgBBwcHCggKEwoKEygaFhooKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKP/AABEIACAAGAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/APDrGw6cV0FjYdOKuWNh04rfsbDpxX3OJxheS4/bUqWNh04q79g9q3rGw6cVe+we1eLUxnvH6fg8f+7WpztjYdOK6CxsOnFXLGw6cV0FjYdOK8/E4w/nrJcftqU7Gw6cVe+we1b1jYdOKvfYPavEqYzU/T8Hj/3a1P/Z"

type Spec struct {
	WithCover  bool
	Name       string
	Title      string
	Author     string
	Genres     []string
	Series     string
	SeriesNo   string
	Annotation string
	Lang       string
	Date       string
	Dir        string
	Format     Format
	Payload    string
	Inp        []string
}

type Book struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Format     string   `json:"format"`
	Title      string   `json:"title"`
	Author     string   `json:"author"`
	Genres     []string `json:"genres,omitempty"`
	Series     string   `json:"series,omitempty"`
	SeriesNo   string   `json:"seriesNo,omitempty"`
	Annotation string   `json:"annotation,omitempty"`
	Lang       string   `json:"lang,omitempty"`
	Date       string   `json:"date,omitempty"`
	Dir        string   `json:"dir"`
	Size       int64    `json:"size"`
}

type Manifest struct {
	Root     string   `json:"root"`
	Books    []Book   `json:"books"`
	Catalogs []string `json:"catalogs"`
}

func Corpus() []Spec {
	return []Spec{
		{
			Name: "master", Title: "Мастер и Маргарита", Author: "Булгаков Михаил", WithCover: true,
			Genres: []string{"classic"}, Series: "Творения", SeriesNo: "1",
			Annotation: "Роман о визите дьявола в Москву.", Lang: "ru", Date: "2020-01-01",
			Dir: "", Format: FB2, Payload: strings.Repeat("мастер ", 200),
		},
		{
			Name: "war_and_peace", Title: "Война и мир", Author: "Толстой Лев",
			Genres: []string{"classic"}, Annotation: "Роман-эпопея.", Lang: "ru", Date: "2019-05-04",
			Dir: "", Format: FB2, Payload: strings.Repeat("война ", 300),
		},
		{
			Name: "duplicate_title", Title: "Война и мир", Author: "Толстой Лев", WithCover: true,
			Genres: []string{"classic"}, Lang: "ru", Date: "2019-05-04",
			Dir: "", Format: EPUB, Payload: strings.Repeat("duplicate ", 120),
		},
		{
			Name: "mars", Title: "Марс", Author: "Брэдбери Рэй",
			Lang: "ru", Date: "2018-02-02", Dir: "scifi",
			Format: FB2, Payload: strings.Repeat("марс ", 150),
		},
		{
			Name: "harry", Title: "Harry Potter", Author: "Rowling J",
			Genres: []string{"fantasy"}, Series: "Harry Potter", SeriesNo: "1",
			Lang: "en", Date: "2017-09-09", Dir: "scifi", Format: ZIP,
			Payload: strings.Repeat("potter ", 100),
		},
		{
			Name: "inpx_book", Title: "Inpx Книга", Author: "Тест Тест",
			Genres: []string{"test"}, Dir: "incatalog", Format: INPX,
			Lang: "ru", Date: "2021-03-03",
		},
		{
			Name: "broken", Format: BAD, Dir: "", Payload: "not a book at all",
		},
	}
}

func Generate(root string, specs []Spec) (*Manifest, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	man := &Manifest{Root: root}
	cats := map[string]bool{".": true}
	for _, sp := range specs {
		rel, err := writeSpec(root, sp)
		if err != nil {
			return nil, err
		}
		if sp.Format == BAD {
			continue
		}
		fi, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			return nil, err
		}
		book := Book{
			Name:       sp.Name,
			Path:       filepath.ToSlash(rel),
			Format:     string(sp.Format),
			Title:      sp.Title,
			Author:     sp.Author,
			Genres:     sp.Genres,
			Series:     sp.Series,
			SeriesNo:   sp.SeriesNo,
			Annotation: sp.Annotation,
			Lang:       sp.Lang,
			Date:       sp.Date,
			Dir:        sp.Dir,
			Size:       fi.Size(),
		}
		man.Books = append(man.Books, book)
		cats[sp.Dir] = true
		if sp.Format == INPX {
			cats[filepath.ToSlash(filepath.Join(sp.Dir, sp.Name+".inpx"))] = false
		}
	}
	names := make([]string, 0, len(cats))
	for name := range cats {
		names = append(names, name)
	}
	sort.Strings(names)
	man.Catalogs = names
	return man, nil
}

func writeSpec(root string, sp Spec) (string, error) {
	dir := filepath.Join(root, filepath.FromSlash(sp.Dir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	switch sp.Format {
	case FB2:
		return writeFB2(dir, sp)
	case EPUB:
		return writeEPUB(dir, sp)
	case ZIP:
		return writeZip(dir, sp)
	case INPX:
		return writeInpx(dir, sp)
	case BAD:
		return writeBad(dir, sp)
	default:
		return "", fmt.Errorf("testcorpus: unknown format %q", sp.Format)
	}
}

func writeFB2(dir string, sp Spec) (string, error) {
	name := sp.Name + ".fb2"
	return filepath.ToSlash(filepath.Join(sp.Dir, name)), os.WriteFile(filepath.Join(dir, name), []byte(FB2Bytes(sp)), 0o644)
}

func writeEPUB(dir string, sp Spec) (string, error) {
	name := sp.Name + ".epub"
	data, err := EPUBBytes(sp)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(sp.Dir, name)), os.WriteFile(filepath.Join(dir, name), data, 0o644)
}

func writeZip(dir string, sp Spec) (string, error) {
	name := sp.Name + ".zip"
	inner := sp.Name + ".fb2"
	data, err := ZipBytes(map[string][]byte{inner: []byte(FB2Bytes(sp))})
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(sp.Dir, name)), os.WriteFile(filepath.Join(dir, name), data, 0o644)
}

func writeBad(dir string, sp Spec) (string, error) {
	name := sp.Name + ".fb2"
	payload := sp.Payload
	if payload == "" {
		payload = "not a book at all"
	}
	return filepath.ToSlash(filepath.Join(sp.Dir, name)), os.WriteFile(filepath.Join(dir, name), []byte(payload), 0o644)
}

func writeInpx(dir string, sp Spec) (string, error) {
	lines := sp.Inp
	if len(lines) == 0 {
		lines = []string{inpLine(sp)}
	}
	folder := sp.Name + ".zip"
	inner := sp.Name + ".fb2"
	zipData, err := ZipBytes(map[string][]byte{inner: []byte(FB2Bytes(sp))})
	if err != nil {
		return "", err
	}
	inpxData, err := ZipBytes(map[string][]byte{
		"list.inp": []byte(strings.Join(lines, "\n") + "\n"),
		folder:     zipData,
	})
	if err != nil {
		return "", err
	}
	name := sp.Name + ".inpx"
	return filepath.ToSlash(filepath.Join(sp.Dir, name)), os.WriteFile(filepath.Join(dir, name), inpxData, 0o644)
}

func inpLine(sp Spec) string {
	fields := []string{
		sp.Author,
		strings.Join(sp.Genres, ":"),
		sp.Title,
		sp.Series,
		sp.SeriesNo,
		sp.Name + "." + strings.ToLower(string(sp.Format)),
		fmt.Sprintf("%d", len(sp.Payload)),
		"1",
		"0",
		strings.ToLower(string(sp.Format)),
		sp.Date,
		sp.Lang,
	}
	return strings.Join(fields, "\x04")
}

func FB2Bytes(sp Spec) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:xlink="http://www.w3.org/1999/xlink">`)
	b.WriteString(`<description><title-info>`)
	if sp.WithCover {
		b.WriteString(`<coverpage><image xlink:href="#cover"/></coverpage>`)
	}
	if len(sp.Genres) > 0 {
		fmt.Fprintf(&b, "<genre>%s</genre>", escape(sp.Genres[0]))
	}
	if sp.Author != "" {
		first, last := splitAuthor(sp.Author)
		fmt.Fprintf(&b, "<author><first-name>%s</first-name><last-name>%s</last-name></author>", escape(first), escape(last))
	}
	fmt.Fprintf(&b, "<book-title>%s</book-title>", escape(sp.Title))
	if sp.Annotation != "" {
		fmt.Fprintf(&b, "<annotation><p>%s</p></annotation>", escape(sp.Annotation))
	}
	if sp.Series != "" {
		num := sp.SeriesNo
		if num == "" {
			num = "0"
		}
		fmt.Fprintf(&b, `<sequence name="%s" number="%s"/>`, escape(sp.Series), escape(num))
	}
	lang := sp.Lang
	if lang == "" {
		lang = "ru"
	}
	fmt.Fprintf(&b, "<lang>%s</lang>", escape(lang))
	b.WriteString(`</title-info>`)
	date := sp.Date
	if date == "" {
		date = "2020-01-01"
	}
	fmt.Fprintf(&b, `<document-info><date value="%s"/></document-info>`, escape(date))
	b.WriteString(`</description><body><section><title><p>Глава первый</p></title>`)
	fmt.Fprintf(&b, "<p>%s</p>", escape(sp.Payload))
	b.WriteString(`</section></body>`)
	if sp.WithCover {
		b.WriteString(`<binaries><binary id="cover" content-type="image/jpeg">`)
		b.WriteString(coverJPEGb64)
		b.WriteString(`</binary></binaries>`)
	}
	b.WriteString(`</FictionBook>`)
	return []byte(b.String())
}

func EPUBBytes(sp Spec) ([]byte, error) {
	container := `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`
	coverItem := ""
	if sp.WithCover {
		coverItem = `<item id="cover" href="cover.jpg" media-type="image/jpeg"/>`
	}
	opf := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uid">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>%s</dc:title>
<dc:creator>%s</dc:creator>
<dc:language>%s</dc:language>
<dc:date>%s</dc:date>
<dc:description>%s</dc:description>
%s%s
</metadata>
<manifest><item id="c1" href="chapter1.xhtml" media-type="application/xhtml+xml"/>%s</manifest>
<spine><itemref idref="c1"/></spine>
</package>`,
		escape(sp.Title), escape(sp.Author), epubLang(sp.Lang), escape(sp.Date), escape(sp.Annotation),
		epubSubjects(sp), epubMeta(sp), coverItem)
	xhtml := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>%s</title></head>
<body><h1>%s</h1><p>%s</p></body></html>`, escape(sp.Title), escape(sp.Title), escape(sp.Payload))
	files := map[string][]byte{
		"META-INF/container.xml": []byte(container),
		"content.opf":            []byte(opf),
		"chapter1.xhtml":         []byte(xhtml),
	}
	if sp.WithCover {
		cover, err := base64.StdEncoding.DecodeString(coverJPEGb64)
		if err != nil {
			return nil, err
		}
		files["cover.jpg"] = cover
	}
	return ZipBytes(files)
}

func epubSubjects(sp Spec) string {
	var b strings.Builder
	for _, g := range sp.Genres {
		b.WriteString("<dc:subject>" + escape(g) + "</dc:subject>")
	}
	return b.String()
}

func epubMeta(sp Spec) string {
	var b strings.Builder
	if sp.Series != "" {
		fmt.Fprintf(&b, `<meta name="calibre:series" content="%s"/>`, escape(sp.Series))
	}
	return b.String()
}

func epubLang(lang string) string {
	if lang == "" {
		return "ru"
	}
	return lang
}

func ZipBytes(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func splitAuthor(full string) (string, string) {
	parts := strings.Fields(full)
	if len(parts) == 0 {
		return "", ""
	}
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], strings.Join(parts[1:], " ")
}

func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '&':
			b.WriteString("&amp;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (m *Manifest) Write(path string) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func ReadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	man := &Manifest{}
	if err := json.Unmarshal(data, man); err != nil {
		return nil, err
	}
	return man, nil
}

func (m *Manifest) ByName(name string) (Book, bool) {
	for _, b := range m.Books {
		if b.Name == name {
			return b, true
		}
	}
	return Book{}, false
}
