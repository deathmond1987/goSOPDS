package opds

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/covers"
	"gosopds/internal/store"
)

const (
	mimeFB2    = "application/fb2+xml"
	mimeFB2Zip = "application/fb2+zip"
	mimeEPUB   = "application/epub+zip"
	mimeMOBI   = "application/x-mobipocket-ebook"
	mimeZIP    = "application/zip"
)

var nozipFormats = map[string]bool{"epub": true, "mobi": true}

const maxConcurrentConverts = 2

var convertTimeout = 5 * time.Minute

var maxExtractEntrySize int64 = 512 << 20

var errEntryTooLarge = errors.New("zip entry too large")

var translitMap = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e",
	'з': "z", 'и': "i", 'й': "j", 'к': "k", 'л': "l", 'м': "m", 'н': "n",
	'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "h", 'ъ': "'", 'ы': "y", 'ь': "'", 'э': "e",
	'А': "A", 'Б': "B", 'В': "V", 'Г': "G", 'Д': "D", 'Е': "E", 'Ё': "E",
	'З': "Z", 'И': "I", 'Й': "J", 'К': "K", 'Л': "L", 'М': "M", 'Н': "N",
	'О': "O", 'П': "P", 'Р': "R", 'С': "S", 'Т': "T", 'У': "U", 'Ф': "F",
	'Х': "H", 'Ъ': "'", 'Ы': "Y", 'Ь': "'", 'Э': "E",
}

var translitPairs = []struct{ from, to string }{
	{"ж", "zh"}, {"ц", "ts"}, {"ч", "ch"}, {"ш", "sh"}, {"щ", "sch"},
	{"ю", "ju"}, {"я", "ja"},
	{"Ж", "Zh"}, {"Ц", "Ts"}, {"Ч", "Ch"}, {"Ш", "Sh"}, {"Щ", "Sch"},
	{"Ю", "Ju"}, {"Я", "Ja"},
	{"«", ""}, {"»", ""}, {"\"", ""}, {"\n", "_"}, {" ", "_"},
	{"'", ""}, {":", "_"}, {"№", "N"},
}

func translit(s string) string {
	var b strings.Builder
	for _, r := range s {
		if rep, ok := translitMap[r]; ok {
			b.WriteString(rep)
		} else {
			b.WriteRune(r)
		}
	}
	out := b.String()
	for _, p := range translitPairs {
		out = strings.ReplaceAll(out, p.from, p.to)
	}
	return out
}

func toASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > 0x7f {
			b.WriteByte('?')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mimeFor(ext string) string {
	switch strings.ToLower(ext) {
	case "xml":
		return "application/xml"
	case "fb2":
		return mimeFB2
	case "epub":
		return mimeEPUB
	case "mobi":
		return mimeMOBI
	case "zip":
		return mimeZIP
	case "pdf":
		return "application/pdf"
	case "doc", "docx":
		return "application/msword"
	case "djvu":
		return "image/vnd.djvu"
	case "txt":
		return "text/plain"
	case "rtf":
		return "text/rtf"
	default:
		return "application/octet-stream"
	}
}

func zipMimeFor(mime string) string {
	if mime == mimeFB2 {
		return mimeFB2Zip
	}
	return mime + "+zip"
}

type deliverySettings struct {
	titleAsFilename bool
	fb2toepub       string
	fb2tomobi       string
}

func loadDeliverySettings(st *store.Store) deliverySettings {
	ds := deliverySettings{titleAsFilename: true}
	vals := settingValues(st, "GOSOPDS_TITLE_AS_FILENAME", "GOSOPDS_FB2TOEPUB", "GOSOPDS_FB2TOMOBI")
	if v, ok := vals["GOSOPDS_TITLE_AS_FILENAME"]; ok && v != "" {
		ds.titleAsFilename = !(v == "0" || strings.EqualFold(v, "false") || strings.EqualFold(v, "no") || strings.EqualFold(v, "off"))
	}
	ds.fb2toepub = vals["GOSOPDS_FB2TOEPUB"]
	ds.fb2tomobi = vals["GOSOPDS_FB2TOMOBI"]
	return ds
}

func FileName(b store.Book, titleAsFilename bool) string {
	return downloadName(b, titleAsFilename)
}

func downloadName(b store.Book, titleAsFilename bool) string {
	if titleAsFilename {
		return toASCII(translit(b.Title + "." + b.Ext))
	}
	return toASCII(translit(b.Filename))
}

func (s *Server) getBook(uid uint64) (store.Book, bool) {
	var b store.Book
	found := false
	s.st.View(func(tx *bolt.Tx) error {
		b, found = store.GetBook(tx, uid)
		return nil
	})
	return b, found
}

func (s *Server) resolveSourceFile(b store.Book) (string, bool, error) {
	plainPath, archivePath, entryName := covers.ResolveSource(b, s.cfg.RootLib)
	if plainPath != "" {
		if _, err := os.Stat(plainPath); err != nil {
			return "", false, err
		}
		return plainPath, false, nil
	}
	tmp, err := extractZipEntry(archivePath, entryName, s.cfg.TempDir)
	if err != nil {
		return "", false, err
	}
	return tmp, true, nil
}

func extractZipEntry(archivePath, entryName, dir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return "", err
	}
	for _, zf := range zr.File {
		if zf.Name != entryName {
			continue
		}
		if zf.UncompressedSize64 > uint64(maxExtractEntrySize) {
			return "", errEntryTooLarge
		}
		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			rc.Close()
			return "", err
		}
		tmp, err := os.CreateTemp(dir, "sopds-book-*"+filepath.Ext(entryName))
		if err != nil {
			rc.Close()
			return "", err
		}
		n, cerr := io.Copy(tmp, io.LimitReader(rc, maxExtractEntrySize+1))
		rc.Close()
		tmp.Close()
		if cerr != nil {
			os.Remove(tmp.Name())
			return "", cerr
		}
		if n > maxExtractEntrySize {
			os.Remove(tmp.Name())
			return "", errEntryTooLarge
		}
		return tmp.Name(), nil
	}
	return "", os.ErrNotExist
}

func (s *Server) buildZipTemp(srcPath, entryName string) (string, error) {
	if err := os.MkdirAll(s.cfg.TempDir, 0o755); err != nil {
		return "", err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(s.cfg.TempDir, "sopds-zip-*.zip")
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(tmp)
	wf, werr := zw.Create(entryName)
	if werr == nil {
		_, werr = io.Copy(wf, src)
	}
	if werr == nil {
		werr = zw.Close()
	}
	if werr != nil {
		zw.Close()
		tmp.Close()
		os.Remove(tmp.Name())
		return "", werr
	}
	if cerr := tmp.Close(); cerr != nil {
		os.Remove(tmp.Name())
		return "", cerr
	}
	return tmp.Name(), nil
}

func (s *Server) serveAttachment(w http.ResponseWriter, r *http.Request, f *os.File, mime, dlname string) {
	w.Header().Set("Content-Type", mime+`; name="`+dlname+`"`)
	w.Header().Set("Content-Disposition", `attachment; filename="`+dlname+`"`)
	w.Header().Set("Content-Transfer-Encoding", "binary")
	http.ServeContent(w, r, dlname, time.Time{}, f)
}

func (s *Server) downloadHandler(w http.ResponseWriter, r *http.Request, uid uint64, flag string) {
	b, found := s.getBook(uid)
	if !found || b.Avail == 0 {
		http.NotFound(w, r)
		return
	}
	s.noteShelf(r, uid)
	ds := loadDeliverySettings(s.st)
	transname := downloadName(b, ds.titleAsFilename)
	srcPath, isTmp, err := s.resolveSourceFile(b)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if isTmp {
		defer os.Remove(srcPath)
	}
	if flag == "1" {
		zipPath, zerr := s.buildZipTemp(srcPath, transname)
		if zerr != nil {
			http.NotFound(w, r)
			return
		}
		defer os.Remove(zipPath)
		zf, oerr := os.Open(zipPath)
		if oerr != nil {
			http.NotFound(w, r)
			return
		}
		defer zf.Close()
		mime := mimeZIP
		if strings.EqualFold(b.Ext, "fb2") {
			mime = mimeFB2Zip
		}
		s.serveAttachment(w, r, zf, mime, transname+".zip")
		return
	}
	f, oerr := os.Open(srcPath)
	if oerr != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	s.serveAttachment(w, r, f, mimeFor(b.Ext), transname)
}

func (s *Server) convertHandler(w http.ResponseWriter, r *http.Request, uid uint64, ctype string) {
	if ctype != "epub" && ctype != "mobi" {
		http.NotFound(w, r)
		return
	}
	b, found := s.getBook(uid)
	if !found || b.Avail == 0 {
		http.NotFound(w, r)
		return
	}
	if !strings.EqualFold(b.Ext, "fb2") {
		http.NotFound(w, r)
		return
	}
	s.noteShelf(r, uid)
	ds := loadDeliverySettings(s.st)
	converter := ds.fb2toepub
	if ctype == "mobi" {
		converter = ds.fb2tomobi
	}
	if converter == "" {
		http.NotFound(w, r)
		return
	}
	if s.convSem != nil {
		select {
		case s.convSem <- struct{}{}:
			defer func() { <-s.convSem }()
		default:
			http.Error(w, "too many conversions in progress", http.StatusServiceUnavailable)
			return
		}
	}
	srcPath, isTmp, err := s.resolveSourceFile(b)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if isTmp {
		defer os.Remove(srcPath)
	}
	if err := os.MkdirAll(s.cfg.TempDir, 0o755); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	out, err := os.CreateTemp(s.cfg.TempDir, "sopds-conv-*")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	outName := out.Name()
	out.Close()
	defer os.Remove(outName)
	ctx, cancel := context.WithTimeout(r.Context(), convertTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, converter, srcPath, outName)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		http.NotFound(w, r)
		return
	}
	fi, serr := os.Stat(outName)
	if serr != nil || fi.Size() == 0 {
		http.NotFound(w, r)
		return
	}
	of, oerr := os.Open(outName)
	if oerr != nil {
		http.NotFound(w, r)
		return
	}
	defer of.Close()
	transname := downloadName(b, ds.titleAsFilename)
	if ds.titleAsFilename {
		transname = strings.ReplaceAll(transname, "/", "_")
	}
	base := strings.TrimSuffix(transname, filepath.Ext(transname))
	s.serveAttachment(w, r, of, mimeFor(ctype), base+"."+ctype)
}
