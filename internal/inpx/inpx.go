package inpx

import (
	"archive/zip"
	"bufio"
	"bytes"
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

func (f *File) ParseEntry(rc io.Reader) ([]*Record, error) {
	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var out []*Record
	for scanner.Scan() {
		line := scanner.Bytes()
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		rec := f.ParseLine(line)
		if rec == nil {
			continue
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	return out, nil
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
