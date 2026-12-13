package inpx

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

const (
	FieldAuthor  = "AUTHOR"
	FieldGenre   = "GENRE"
	FieldTitle   = "TITLE"
	FieldSeries  = "SERIES"
	FieldSerNo   = "SERNO"
	FieldFile    = "FILE"
	FieldSize    = "SIZE"
	FieldLibID   = "LIBID"
	FieldDel     = "DEL"
	FieldExt     = "EXT"
	FieldDate    = "DATE"
	FieldLang    = "LANG"
	FieldInsNo   = "INSNO"
	FieldFolder  = "FOLDER"
	FieldLibRate = "LIBRATE"
	FieldKeyword = "KEYWORDS"
)

var DefaultFormat = []string{
	FieldAuthor, FieldGenre, FieldTitle, FieldSeries, FieldSerNo,
	FieldFile, FieldSize, FieldLibID, FieldDel, FieldExt, FieldDate, FieldLang,
}

var separator = []byte{0x04}

var multiValueFields = map[string]bool{
	FieldAuthor: true,
	FieldGenre:  true,
	FieldSeries: true,
}

type File struct {
	Path    string
	zf      *zip.Reader
	osFile  *os.File
	Format  []string
	Folders bool
}

type Entry struct {
	Name    string
	Size    int64
	ModTime time.Time
}

type Record struct {
	Values  map[string]string
	Authors []string
	Genres  []string
	Series  []string
}

func (r *Record) Get(field string) string {
	if r.Values == nil {
		return ""
	}
	return r.Values[field]
}

func Open(p string) (*File, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("read zip: %w", err)
	}
	file := &File{Path: p, zf: zr, osFile: f, Format: DefaultFormat}
	for _, e := range zr.File {
		if e.Name == "structure.info" {
			rc, err := e.Open()
			if err != nil {
				f.Close()
				return nil, err
			}
			raw, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				f.Close()
				return nil, err
			}
			file.Format = strings.Split(string(raw), ";")
			for _, k := range file.Format {
				if k == FieldFolder {
					file.Folders = true
				}
			}
			return file, nil
		}
	}
	return file, nil
}

func (f *File) Close() error {
	if f.osFile != nil {
		return f.osFile.Close()
	}
	return nil
}

func (f *File) InpEntries() ([]Entry, error) {
	var out []Entry
	for _, e := range f.zf.File {
		ext := strings.ToLower(path.Ext(e.Name))
		if ext != ".inp" {
			continue
		}
		out = append(out, Entry{
			Name:    e.Name,
			Size:    int64(e.UncompressedSize64),
			ModTime: e.Modified,
		})
	}
	return out, nil
}

func (f *File) OpenEntry(name string) (io.ReadCloser, error) {
	for _, e := range f.zf.File {
		if e.Name == name {
			return e.Open()
		}
	}
	return nil, fmt.Errorf("entry not found: %s", name)
}

const maxInpLine = 16 * 1024 * 1024

var errLineTooLong = errors.New("inpx: line too long")

// ParseEntry читает записи entry построчно.
func (f *File) ParseEntry(rc io.Reader) ([]*Record, error) {
	recs, _, err := f.ParseEntryWithSkipped(rc)
	return recs, err
}

// ParseEntryWithSkipped — то же, что ParseEntry, но дополнительно возвращает
// число пропущенных сверхдлинных строк. Одиночная сверхдлинная строка
// пропускается ПОЧАСНО и не обрывает парсинг остального entry (BUG-73);
// прерыванием является только ошибка ввода-вывода — при ней возвращаются
// уже разобранные записи вместе с ошибкой.
func (f *File) ParseEntryWithSkipped(rc io.Reader) ([]*Record, int, error) {
	r := bufio.NewReaderSize(rc, 64*1024)
	var out []*Record
	skipped := 0
	for {
		line, err := readBoundedLine(r, maxInpLine)
		if err != nil {
			switch {
			case errors.Is(err, errLineTooLong):
				skipped++
				continue
			case errors.Is(err, io.EOF):
				return out, skipped, nil
			default:
				return out, skipped, err
			}
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		rec := f.ParseLine(line)
		if rec == nil {
			continue
		}
		out = append(out, rec)
	}
}

// readBoundedLine читает одну строку (без завершающих \n или \r\n). Если строка
// длиннее max байт, её остаток считывается и отбрасывается, возвращается
// errLineTooLong.
func readBoundedLine(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			buf = append(buf, chunk...)
		}
		if len(buf) > max {
			// строка уже длиннее лимита: доесть остаток (если есть) и отбросить
			if err != bufio.ErrBufferFull {
				return nil, errLineTooLong
			}
			for {
				_, derr := r.ReadSlice('\n')
				if derr == nil || derr == io.EOF {
					return nil, errLineTooLong
				}
				if derr != bufio.ErrBufferFull {
					return nil, derr
				}
			}
		}
		switch {
		case err == nil:
			return trimEOL(buf), nil
		case err == io.EOF:
			if len(buf) == 0 {
				return nil, io.EOF
			}
			return trimEOL(buf), nil
		case err != bufio.ErrBufferFull:
			return buf, err
		}
	}
}

func trimEOL(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	return bytes.TrimSuffix(b, []byte("\r"))
}

func (f *File) ParseLine(line []byte) *Record {
	parts := bytes.Split(line, separator)
	rec := &Record{Values: make(map[string]string, len(f.Format))}
	for idx, key := range f.Format {
		var val string
		if idx < len(parts) {
			val = string(parts[idx])
		}
		if multiValueFields[key] {
			items := strings.Split(val, ":")
			var cleaned []string
			for _, it := range items {
				if it != "" {
					cleaned = append(cleaned, it)
				}
			}
			switch key {
			case FieldAuthor:
				rec.Authors = cleaned
			case FieldGenre:
				rec.Genres = cleaned
			case FieldSeries:
				rec.Series = cleaned
			}
			continue
		}
		rec.Values[key] = val
	}
	if !f.Folders {
		rec.Values[FieldFolder] = ""
	}
	return rec
}

func (f *File) EntryFolder(entryName string, rec *Record) string {
	if f.Folders {
		return rec.Values[FieldFolder]
	}
	name := path.Base(entryName)
	base := strings.TrimSuffix(name, path.Ext(name))
	return base + ".zip"
}

func IsDeleted(rec *Record) bool {
	v := strings.TrimSpace(rec.Values[FieldDel])
	return v != "" && v != "0"
}
