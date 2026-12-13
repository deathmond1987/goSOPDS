package bot

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strconv"
	"strings"

	"gosopds/internal/covers"
	"gosopds/internal/store"

	bolt "go.etcd.io/bbolt"
)

var errFileNotFound = errors.New("404 Файл не найден")

const fileNameLimit = 50

var invalidFileNameChars = strings.NewReplacer(
	"\x00", "_",
	"\\", "_",
	"/", "_",
	":", "_",
	"*", "_",
	`"`, "_",
	"<", "_",
	">", "_",
	"|", "_",
)

func makeValidFileName(name string) (string, error) {
	f := invalidFileNameChars.Replace(name)
	f = strings.TrimSpace(f)
	for len(f) > 0 && (strings.HasSuffix(f, ".") || strings.HasSuffix(f, "_")) {
		f = f[:len(f)-1]
	}
	if f == "" {
		return "", errors.New("Invalid filename")
	}
	return f, nil
}

func makeValidFileNameOrEmpty(name string) string {
	f, err := makeValidFileName(name)
	if err != nil {
		return ""
	}
	return f
}

func gunzipIfPacked(data []byte) []byte {
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		return data
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return data
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		return data
	}
	return out
}

func botFileName(author, title, fallback, ext string) string {
	var sb strings.Builder
	names := strings.Split(author, ",")
	words := strings.Fields(names[0])
	for i, w := range words {
		if i == 0 {
			sb.WriteString(w)
			continue
		}
		if i == 1 {
			sb.WriteString(" ")
		}
		runes := []rune(w)
		if len(runes) == 0 {
			continue
		}
		sb.WriteString(string(runes[0]) + ".")
	}
	if len(names) > 1 {
		sb.WriteString(" и др.")
	}
	at0 := sb.String()
	at1 := ""
	if title != "" {
		at1 = "_" + title
	}
	combined := at0
	if at1 != "" {
		combined += at1
	}
	fileName := makeValidFileNameOrEmpty(combined)
	if fileName == "" {
		fileName = makeValidFileNameOrEmpty(at0)
	}
	if fileName == "" {
		fileName = makeValidFileNameOrEmpty(at1)
	}
	if fileName == "" {
		fileName = makeValidFileNameOrEmpty(fallback)
	}
	if fileName == "" {
		fileName = "book"
	}
	if r := []rune(fileName); len(r) > fileNameLimit {
		fileName = string(r[:fileNameLimit]) + "_"
	}
	if ext != "" {
		suffix := "." + ext
		if !strings.HasSuffix(fileName, suffix) {
			fileName += suffix
		}
	}
	return fileName
}

func (b *Bot) bookByUID(uid string) (store.Book, bool) {
	id, err := strconv.ParseUint(strings.TrimSpace(uid), 10, 64)
	if err != nil {
		return store.Book{}, false
	}
	var bk store.Book
	var found bool
	_ = b.st.View(func(tx *bolt.Tx) error {
		bk, found = store.GetBook(tx, id)
		return nil
	})
	return bk, found
}

func (b *Bot) bookFile(uid string) ([]byte, string, string, error) {
	bk, found := b.bookByUID(uid)
	if !found {
		return nil, "", "", errFileNotFound
	}
	data, err := covers.ReadSource(bk, b.cfg.RootLib)
	if err != nil {
		return nil, "", "", errFileNotFound
	}
	data = gunzipIfPacked(data)
	info := b.bookInfoOf(bk)
	filename := botFileName(info.Author, info.Title, bk.Filename, info.Ext)
	return data, filename, formatMimeType(info.Ext), nil
}
