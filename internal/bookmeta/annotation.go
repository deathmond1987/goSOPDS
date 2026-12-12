package bookmeta

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"

	"gosopds/internal/store"
)

func AnnotationExt(ext string) bool {
	switch strings.ToLower(ext) {
	case "fb2", "fb2.zip", "epub", "mobi", "zip", "pdf", "djvu", "doc", "docx", "rtf", "txt", "xml":
		return true
	}
	return false
}

func AnnotationFromBook(b store.Book, data []byte) string {
	if strings.EqualFold(b.Ext, "epub") {
		meta, err := Parse(data, b.Filename)
		if err != nil {
			return ""
		}
		return Normalize(meta, nil).Annotation
	}
	if text, ok := FB2Annotation(data); ok {
		return text
	}
	return ""
}

func FB2Annotation(data []byte) (string, bool) {
	if len(data) > 1 && data[0] == 'P' && data[1] == 'K' {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return "", false
		}
		for _, zf := range zr.File {
			lower := strings.ToLower(zf.Name)
			if !strings.HasSuffix(lower, ".fb2") && !strings.HasSuffix(lower, ".xml") {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				continue
			}
			inner, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				continue
			}
			if text, ok := fb2AnnotationXML(inner); ok {
				return text, true
			}
		}
		return "", false
	}
	return fb2AnnotationXML(data)
}

func fb2AnnotationXML(data []byte) (string, bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var inDesc, inTitleInfo, inAnn bool
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "description":
				inDesc = true
			case "title-info":
				inTitleInfo = inDesc
			case "annotation":
				inAnn = inDesc && inTitleInfo
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "annotation":
				inAnn = false
			case "title-info":
				inTitleInfo = false
			case "description":
				inDesc = false
			}
		case xml.CharData:
			if inAnn {
				b.Write(el)
			}
		}
	}
	text := strings.TrimSpace(b.String())
	return text, text != ""
}
