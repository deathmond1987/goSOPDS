package charset

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

var declRe = regexp.MustCompile(`(?i)<\?xml[^>]*encoding\s*=\s*["']([^"']+)["']`)

var encAttrDQ = regexp.MustCompile(`(?i)(<\?xml[^>]*?\bencoding\s*=\s*)"[^"]*"`)
var encAttrSQ = regexp.MustCompile(`(?i)(<\?xml[^>]*?\bencoding\s*=\s*)'[^']*'`)

var named = map[string]encoding.Encoding{
	"windows-1251": charmap.Windows1251,
	"cp1251":       charmap.Windows1251,
	"1251":         charmap.Windows1251,
	"ansi-1251":    charmap.Windows1251,
	"koi8-r":       charmap.KOI8R,
	"koi8rus":      charmap.KOI8R,
	"koi8-ru":      charmap.KOI8R,
	"koi8-u":       charmap.KOI8U,
	"koi8u":        charmap.KOI8U,
	"iso-8859-5":   charmap.ISO8859_5,
	"iso8859-5":    charmap.ISO8859_5,
	"iso-8859-1":   charmap.ISO8859_1,
	"iso8859-1":    charmap.ISO8859_1,
	"latin1":       charmap.ISO8859_1,
	"latin-1":      charmap.ISO8859_1,
	"iso-8859-2":   charmap.ISO8859_2,
	"windows-1252": charmap.Windows1252,
	"cp1252":       charmap.Windows1252,
}

var fallbacks = []encoding.Encoding{charmap.Windows1251, charmap.KOI8R, charmap.ISO8859_5}

func ToUTF8(data []byte) []byte {
	if utf8.Valid(data) {
		return data
	}
	if enc := sniff(data); enc != nil {
		if out, _, err := transform.Bytes(enc.NewDecoder(), data); err == nil {
			return markUTF8(out)
		}
	}
	for _, enc := range fallbacks {
		out, _, err := transform.Bytes(enc.NewDecoder(), data)
		if err == nil && utf8.Valid(out) {
			return markUTF8(out)
		}
	}
	return data
}

func markUTF8(data []byte) []byte {
	data = encAttrDQ.ReplaceAll(data, []byte("${1}\"utf-8\""))
	return encAttrSQ.ReplaceAll(data, []byte("${1}\"utf-8\""))
}

func sniff(data []byte) encoding.Encoding {
	head := data
	if len(head) > 256 {
		head = head[:256]
	}
	m := declRe.FindSubmatch(head)
	if m == nil {
		return nil
	}
	name := strings.ToLower(strings.TrimSpace(string(m[1])))
	name = strings.ReplaceAll(name, "_", "-")
	return named[name]
}
