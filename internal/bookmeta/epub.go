package bookmeta

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

const (
	opfNS = "http://www.idpf.org/2007/opf"
	dcNS  = "http://purl.org/dc/elements/1.1/"
)

var errEPUB = errors.New("invalid epub")

func parseEPUB(data []byte, filename string) (*Meta, error) {
	m := &Meta{Name: filename, Title: filename, Format: extFormat(filename)}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errEPUB
	}
	opfName, err := epubRootFile(zr)
	if err != nil {
		return nil, err
	}
	f, err := zr.Open(opfName)
	if err != nil {
		return nil, errEPUB
	}
	defer f.Close()
	opf, err := io.ReadAll(io.LimitReader(f, 1048576))
	if err != nil {
		return nil, errEPUB
	}
	extractOPFMeta(opf, m)
	return m, nil
}

func epubRootFile(zr *zip.Reader) (string, error) {
	var container *zip.File
	var opfs []string
	for _, zf := range zr.File {
		if zf.Name == "META-INF/container.xml" {
			container = zf
		}
		if strings.HasSuffix(zf.Name, ".opf") {
			opfs = append(opfs, zf.Name)
		}
	}
	if container != nil {
		if fp, ok := containerOpf(zr, container); ok {
			return fp, nil
		}
	}
	if len(opfs) == 1 {
		return opfs[0], nil
	}
	return "", errEPUB
}

func containerOpf(zr *zip.Reader, container *zip.File) (string, bool) {
	rc, err := container.Open()
	if err != nil {
		return "", false
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return "", false
	}
	fp := containerRootPath(data)
	if fp == "" || !zipHasName(zr, fp) {
		return "", false
	}
	return fp, true
}

func zipHasName(zr *zip.Reader, name string) bool {
	for _, zf := range zr.File {
		if zf.Name == name {
			return true
		}
	}
	return false
}

func containerRootPath(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "rootfile" {
			continue
		}
		var mediaType, fullPath string
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "media-type":
				mediaType = a.Value
			case "full-path":
				fullPath = a.Value
			}
		}
		if mediaType == opfMIME && fullPath != "" {
			return fullPath
		}
	}
}

func normaliseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

type xmlElem struct {
	local string
	space string
}

func extractOPFMeta(opf []byte, m *Meta) {
	dec := xml.NewDecoder(bytes.NewReader(opf))
	var stack []xmlElem
	inPkg, inMeta := false, false
	var capName, capSpace string
	var capBuf strings.Builder
	var curIsMod, curIsAut bool
	var hasTitle bool
	var titleTxt string
	var hasModDate, hasAnyDate bool
	var modDateTxt, anyDateTxt string
	var autCreators, allCreators []string
	var hasLang bool
	var langTxt string
	var subjects []string
	var hasSeriesMeta, hasIndexMeta bool
	var seriesContent, indexContent string
	var hasDesc bool
	var descTxt string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, xmlElem{t.Name.Local, t.Name.Space})
			if !inMeta {
				if t.Name.Space == opfNS && t.Name.Local == "package" {
					inPkg = true
				}
				if inPkg && t.Name.Space == opfNS && t.Name.Local == "metadata" && len(stack) >= 2 {
					inMeta = true
				}
				continue
			}
			if t.Name.Space == dcNS && capName == "" {
				switch t.Name.Local {
				case "title":
					if !hasTitle {
						capName, capSpace = "title", dcNS
						capBuf.Reset()
					}
				case "date":
					capName, capSpace = "date", dcNS
					capBuf.Reset()
					curIsMod = false
					for _, a := range t.Attr {
						if a.Name.Local == "event" && a.Value == "modification" {
							curIsMod = true
						}
					}
				case "creator":
					capName, capSpace = "creator", dcNS
					capBuf.Reset()
					curIsAut = false
					for _, a := range t.Attr {
						if a.Name.Local == "role" && a.Value == "aut" {
							curIsAut = true
						}
					}
				case "language":
					if !hasLang {
						capName, capSpace = "language", dcNS
						capBuf.Reset()
					}
				case "subject":
					capName, capSpace = "subject", dcNS
					capBuf.Reset()
				case "description":
					if !hasDesc {
						capName, capSpace = "description", dcNS
						capBuf.Reset()
					}
				}
			} else if t.Name.Space == opfNS && t.Name.Local == "meta" {
				var metaName, content string
				hasContent := false
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "name":
						metaName = a.Value
					case "content":
						content = a.Value
						hasContent = true
					}
				}
				switch metaName {
				case "calibre:series":
					if hasContent && !hasSeriesMeta {
						seriesContent, hasSeriesMeta = content, true
					}
				case "calibre:series_index":
					if hasContent && !hasIndexMeta {
						indexContent, hasIndexMeta = content, true
					}
				}
			}
		case xml.CharData:
			if capName != "" {
				capBuf.Write(t)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if capName != "" {
				if t.Name.Local != capName || t.Name.Space != capSpace {
					continue
				}
				text := capBuf.String()
				switch capName {
				case "title":
					if strings.TrimSpace(text) != "" && !hasTitle {
						titleTxt, hasTitle = text, true
					}
				case "date":
					if strings.TrimSpace(text) != "" {
						if !hasAnyDate {
							anyDateTxt, hasAnyDate = text, true
						}
						if curIsMod && !hasModDate {
							modDateTxt, hasModDate = text, true
						}
					}
				case "creator":
					if strings.TrimSpace(text) != "" {
						allCreators = append(allCreators, text)
						if curIsAut {
							autCreators = append(autCreators, text)
						}
					}
				case "language":
					if strings.TrimSpace(text) != "" && !hasLang {
						langTxt, hasLang = text, true
					}
				case "subject":
					if strings.TrimSpace(text) != "" {
						subjects = append(subjects, text)
					}
				case "description":
					if strings.TrimSpace(text) != "" && !hasDesc {
						descTxt, hasDesc = text, true
					}
				}
				capName, capSpace = "", ""
				continue
			}
			if t.Name.Space == opfNS && t.Name.Local == "metadata" {
				inMeta, inPkg = false, false
			}
		}
	}
	if hasTitle {
		m.Title = titleTxt
	}
	dateRes := ""
	if hasModDate {
		dateRes = modDateTxt
	} else if hasAnyDate {
		dateRes = anyDateTxt
	}
	if d := strings.TrimSpace(dateRes); d != "" {
		m.DocDate = d
	}
	creators := allCreators
	if len(autCreators) > 0 {
		creators = autCreators
	}
	for _, c := range creators {
		m.Authors = append(m.Authors, Author{Name: c})
	}
	if hasLang {
		m.LanguageCode = langTxt
	}
	m.Tags = append(m.Tags, subjects...)
	if hasSeriesMeta {
		if ser := normaliseSpace(seriesContent); ser != "" {
			idx := ""
			if hasIndexMeta {
				idx = normaliseSpace(indexContent)
			}
			m.Series = &SeriesInfo{Title: ser, Index: idx}
		}
	}
	if hasDesc {
		m.Description = strings.TrimSpace(descTxt)
	}
}
