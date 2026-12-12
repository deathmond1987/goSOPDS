package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

type genreRef struct {
	Slug       string `json:"slug"`
	Section    string `json:"section"`
	Subsection string `json:"subsection"`
}

type seriesRef struct {
	Ser string `json:"ser"`
	No  int    `json:"no"`
}

type bookLinks struct {
	Download0   string `json:"download0"`
	Download1   string `json:"download1,omitempty"`
	ConvertEPUB string `json:"convert_epub,omitempty"`
	ConvertMOBI string `json:"convert_mobi,omitempty"`
	ViewHTML    string `json:"viewhtml"`
}

type bookItem struct {
	UID        uint64      `json:"uid"`
	Title      string      `json:"title"`
	Authors    []string    `json:"authors"`
	Genres     []genreRef  `json:"genres"`
	Series     []seriesRef `json:"series"`
	LangCode   int         `json:"lang_code"`
	Docdate    string      `json:"docdate"`
	Filesize   int64       `json:"filesize"`
	Ext        string      `json:"ext"`
	Filename   string      `json:"filename"`
	Path       string      `json:"path"`
	Catalog    string      `json:"catalog"`
	Annotation string      `json:"annotation"`
	Cover      bool        `json:"cover"`
	Doubles    int         `json:"doubles,omitempty"`
	Avail      int         `json:"avail"`
	OnShelf    bool        `json:"on_shelf,omitempty"`
	ReadTime   string      `json:"readtime,omitempty"`
	Links      bookLinks   `json:"links"`
}

func m2mCount(tx *bolt.Tx, bucket, name string) int {
	b := tx.Bucket([]byte(bucket))
	if b == nil {
		return 0
	}
	prefix := []byte(name + "\x00")
	n := 0
	c := b.Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		n++
	}
	return n
}

func genreRec(tx *bolt.Tx, slug string) (store.GenreRec, bool) {
	b := tx.Bucket([]byte("genres"))
	if b == nil {
		return store.GenreRec{}, false
	}
	var rec store.GenreRec
	if json.Unmarshal(b.Get([]byte(slug)), &rec) == nil && rec.Genre != "" {
		return rec, true
	}
	return store.GenreRec{}, false
}

func isNozip(ext string) bool {
	e := strings.ToLower(ext)
	return e == "epub" || e == "mobi"
}

func (s *Server) makeItem(tx *bolt.Tx, b store.Book, set webSettings) bookItem {
	it := bookItem{
		UID: b.UID, Title: b.Title, LangCode: b.LangCode, Docdate: b.Docdate,
		Filesize: b.Filesize, Ext: b.Ext, Filename: b.Filename, Path: b.Path,
		Catalog: b.Catalog, Annotation: b.Annotation, Cover: s.cv.HasCover(b.UID),
		Avail: b.Avail,
	}
	it.Authors = append([]string{}, b.Authors...)
	it.Genres = []genreRef{}
	it.Series = []seriesRef{}
	for _, slug := range b.Genres {
		g := genreRef{Slug: slug, Subsection: slug}
		if rec, ok := genreRec(tx, slug); ok {
			g.Section = rec.Section
			g.Subsection = rec.Subsection
		}
		it.Genres = append(it.Genres, g)
	}
	for _, sr := range b.Series {
		it.Series = append(it.Series, seriesRef{Ser: sr.Ser, No: sr.No})
	}
	if b.Avail != 0 {
		it.Links.Download0 = fmt.Sprintf("/opds/v2/download/%d/0/", b.UID)
		if !isNozip(b.Ext) {
			it.Links.Download1 = fmt.Sprintf("/opds/v2/download/%d/1/", b.UID)
		}
		it.Links.ViewHTML = fmt.Sprintf("/opds/view_html/%d/", b.UID)
		ext := strings.ToLower(b.Ext)
		if ext == "fb2" && set.fb2toepubPath != "" {
			it.Links.ConvertEPUB = fmt.Sprintf("/opds/v2/convert/%d/epub/", b.UID)
		}
		if ext == "fb2" && set.fb2tomobiPath != "" {
			it.Links.ConvertMOBI = fmt.Sprintf("/opds/v2/convert/%d/mobi/", b.UID)
		}
	}
	return it
}
