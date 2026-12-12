package bookmeta

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"gosopds/internal/charset"
)

type fb2Acc struct {
	first strings.Builder
	last  strings.Builder
}

func parseFB2(data []byte, filename string) (*Meta, error) {
	m := &Meta{Name: filename, Title: filename, Format: extFormat(filename)}
	var (
		stack       []string
		inDesc      bool
		descDepth   int
		seenStart   bool
		accs        []fb2Acc
		capF, capL  bool
		capTitle    bool
		hasTitle    bool
		titleBuf    strings.Builder
		capGenre    bool
		genreBuf    strings.Builder
		capLang     bool
		hasLang     bool
		langBuf     strings.Builder
		capP        bool
		pBuf        strings.Builder
		annParts    []string
		capDate     bool
		dateBuf     strings.Builder
		curDateVal  string
		lastDateVal string
		firstDateTx string
		hasFirstDtx bool
		series      *SeriesInfo
	)
	at := func(depth int, names ...string) bool {
		if len(stack) != descDepth+1+depth {
			return false
		}
		for i, n := range names {
			if stack[descDepth+1+i] != n {
				return false
			}
		}
		return true
	}
	dec := xml.NewDecoder(bytes.NewReader(charset.ToUTF8(data)))
loop:
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				if !seenStart {
					return nil, errors.New("empty fb2 document")
				}
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			stack = append(stack, name)
			seenStart = true
			if name == "description" && !inDesc {
				inDesc = true
				descDepth = len(stack) - 1
				continue
			}
			if !inDesc {
				continue
			}
			switch name {
			case "book-title":
				if at(2, "title-info", "book-title") && !hasTitle {
					capTitle = true
					titleBuf.Reset()
				}
			case "author":
				if at(2, "title-info", "author") {
					accs = append(accs, fb2Acc{})
				}
			case "first-name":
				if at(3, "title-info", "author", "first-name") && len(accs) > 0 {
					capF = true
					accs[len(accs)-1].first.Reset()
				}
			case "last-name":
				if at(3, "title-info", "author", "last-name") && len(accs) > 0 {
					capL = true
					accs[len(accs)-1].last.Reset()
				}
			case "genre":
				if at(2, "title-info", "genre") {
					capGenre = true
					genreBuf.Reset()
				}
			case "lang":
				if at(2, "title-info", "lang") && !hasLang {
					capLang = true
					langBuf.Reset()
				}
			case "sequence":
				if at(2, "title-info", "sequence") && series == nil {
					var nm, num string
					hasNm := false
					for _, a := range t.Attr {
						if a.Name.Local == "name" {
							nm = a.Value
							hasNm = true
						}
						if a.Name.Local == "number" {
							num = a.Value
						}
					}
					if hasNm && nm != "" {
						if num == "" {
							num = "0"
						}
						series = &SeriesInfo{
							Title: strings.Trim(nm, StripSymbols),
							Index: strings.Trim(num, StripSymbols),
						}
					}
				}
			case "p":
				if at(3, "title-info", "annotation", "p") {
					capP = true
					pBuf.Reset()
				}
			case "date":
				if at(2, "document-info", "date") {
					capDate = true
					dateBuf.Reset()
					curDateVal = ""
					for _, a := range t.Attr {
						if a.Name.Local == "value" {
							curDateVal = a.Value
						}
					}
				}
			}
		case xml.CharData:
			if !inDesc {
				if len(stack) == 0 && strings.TrimSpace(string(t)) != "" {
					return nil, errors.New("unexpected text outside root")
				}
				continue
			}
			if capTitle {
				titleBuf.Write(t)
			}
			if capF && len(accs) > 0 {
				accs[len(accs)-1].first.Write(t)
			}
			if capL && len(accs) > 0 {
				accs[len(accs)-1].last.Write(t)
			}
			if capGenre {
				genreBuf.Write(t)
			}
			if capLang {
				langBuf.Write(t)
			}
			if capP {
				pBuf.Write(t)
			}
			if capDate {
				dateBuf.Write(t)
			}
		case xml.EndElement:
			name := t.Name.Local
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if name == "description" {
				break loop
			}
			switch {
			case name == "book-title" && capTitle:
				capTitle = false
				if !hasTitle {
					res := strings.Trim(titleBuf.String(), StripSymbols)
					if res != "" {
						m.Title = res
						hasTitle = true
					}
				}
			case name == "author":
				for _, a := range accs {
					f := strings.Trim(a.first.String(), StripSymbols)
					l := strings.Trim(a.last.String(), StripSymbols)
					var parts []string
					if f != "" {
						parts = append(parts, f)
					}
					if l != "" {
						parts = append(parts, l)
					}
					if len(parts) > 0 {
						m.Authors = append(m.Authors, Author{Name: strings.Join(parts, " ")})
					}
				}
				accs = accs[:0]
				capF, capL = false, false
			case name == "first-name":
				capF = false
			case name == "last-name":
				capL = false
			case name == "genre" && capGenre:
				capGenre = false
				m.Tags = append(m.Tags, genreBuf.String())
			case name == "lang" && capLang:
				capLang = false
				if !hasLang {
					res := strings.Trim(langBuf.String(), StripSymbols)
					if res != "" {
						m.LanguageCode = res
						hasLang = true
					}
				}
			case name == "p" && capP:
				capP = false
				if pBuf.Len() > 0 {
					annParts = append(annParts, pBuf.String())
				}
			case name == "date" && capDate:
				capDate = false
				lastDateVal = curDateVal
				if dateBuf.Len() > 0 && !hasFirstDtx {
					firstDateTx = strings.TrimSpace(dateBuf.String())
					hasFirstDtx = true
				}
			}
		}
	}
	m.Series = series
	if len(annParts) > 0 {
		m.Description = strings.Join(annParts, "\n")
	}
	res := lastDateVal
	if res == "" && hasFirstDtx {
		res = firstDateTx
	}
	if res = strings.TrimSpace(res); res != "" {
		m.DocDate = res
	}
	return m, nil
}
