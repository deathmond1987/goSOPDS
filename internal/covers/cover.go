package covers

import (
	_ "embed"
	"errors"
	"strings"
)

//go:embed nocover.jpg
var nocoverJPG []byte

var (
	ErrBookNotFound = errors.New("book not found")
	ErrNoCover      = errors.New("no cover")
)

func NoCover() []byte { return nocoverJPG }

func Extract(data []byte, filename string) ([]byte, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".fb2"):
		return fb2Cover(data)
	case strings.HasSuffix(lower, ".epub"):
		return epubCover(data)
	case strings.HasSuffix(lower, ".mobi"):
		return mobiCover(data)
	case strings.HasSuffix(lower, ".zip"):
		return zipInnerCover(data)
	default:
		return nil, nil
	}
}

func zipInnerCover(data []byte) ([]byte, error) {
	zr, err := openZip(data)
	if err != nil {
		return nil, nil
	}
	for _, zf := range zr.File {
		lower := strings.ToLower(zf.Name)
		if !strings.HasSuffix(lower, ".fb2") && !strings.HasSuffix(lower, ".epub") && !strings.HasSuffix(lower, ".mobi") {
			continue
		}
		inner, err := readZipEntry(zr, zf.Name)
		if err != nil {
			continue
		}
		return Extract(inner, zf.Name)
	}
	return nil, nil
}
