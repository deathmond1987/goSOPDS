package inpx

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildZip(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, content := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOpenDefaultFormat(t *testing.T) {
	p := buildZip(t, "test.inpx", map[string]string{"list.inp": "data"})
	f, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if strings.Join(f.Format, ",") != strings.Join(DefaultFormat, ",") {
		t.Fatalf("format = %v, want default", f.Format)
	}
	if f.Folders {
		t.Fatal("Folders must be false without structure.info")
	}
}

func TestOpenStructureInfo(t *testing.T) {
	p := buildZip(t, "test.inpx", map[string]string{
		"structure.info": "AUTHOR;TITLE;FILE;EXT;DEL;FOLDER",
		"list.inp":       "data",
	})
	f, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if strings.Join(f.Format, ",") != "AUTHOR,TITLE,FILE,EXT,DEL,FOLDER" {
		t.Fatalf("format = %v", f.Format)
	}
	if !f.Folders {
		t.Fatal("Folders must be true when FOLDER in structure.info")
	}
}

func TestParseLine(t *testing.T) {
	f, err := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	line := "A1:A2:\x04g1::g2\x04Title\x04Series X:Series Y\x042\x04book1\x0412345\x04\x040\x04fb2\x042020-01-01\x04ru"
	rec := f.ParseLine([]byte(line))
	if len(rec.Authors) != 2 || rec.Authors[0] != "A1" || rec.Authors[1] != "A2" {
		t.Fatalf("Authors = %v", rec.Authors)
	}
	if len(rec.Genres) != 2 || rec.Genres[1] != "g2" {
		t.Fatalf("Genres = %v", rec.Genres)
	}
	if len(rec.Series) != 2 {
		t.Fatalf("Series = %v", rec.Series)
	}
	if rec.Get(FieldTitle) != "Title" || rec.Get(FieldSerNo) != "2" || rec.Get(FieldSize) != "12345" {
		t.Fatalf("Values = %v", rec.Values)
	}
	if rec.Get(FieldDel) != "0" || rec.Get(FieldExt) != "fb2" || rec.Get(FieldLang) != "ru" {
		t.Fatalf("Values = %v", rec.Values)
	}
}

func TestParseLineShort(t *testing.T) {
	f, err := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rec := f.ParseLine([]byte("OnlyAuthor" + "\x04" + "OnlyGenre"))
	if len(rec.Authors) != 1 || rec.Authors[0] != "OnlyAuthor" {
		t.Fatalf("Authors = %v", rec.Authors)
	}
	if len(rec.Genres) != 1 || rec.Genres[0] != "OnlyGenre" {
		t.Fatalf("Genres = %v", rec.Genres)
	}
	if rec.Get(FieldTitle) != "" || rec.Get(FieldDel) != "" {
		t.Fatalf("missing fields must be empty, got %v", rec.Values)
	}
}

func TestIsDeleted(t *testing.T) {
	f, _ := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	defer f.Close()
	if !IsDeleted(f.ParseLine([]byte("a\x04g\x04t\x04s\x041\x04file\x041\x04\x041\x04fb2\x04d\x04ru"))) {
		t.Fatal("DEL=1 must be deleted")
	}
	if IsDeleted(f.ParseLine([]byte("a\x04g\x04t\x04s\x041\x04file\x041\x04\x040\x04fb2\x04d\x04ru"))) {
		t.Fatal("DEL=0 must not be deleted")
	}
	if IsDeleted(f.ParseLine([]byte("a\x04g\x04t\x04s\x041\x04file\x041\x04\x04 \x04fb2\x04d\x04ru"))) {
		t.Fatal("DEL=' ' must not be deleted")
	}
}

func TestEntryFolder(t *testing.T) {
	f, _ := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	defer f.Close()
	rec := f.ParseLine([]byte("a\x04g\x04t\x04s\x041\x04file\x041\x04\x040\x04fb2\x04d\x04ru"))
	if got := f.EntryFolder("list.inp", rec); got != "list.zip" {
		t.Fatalf("EntryFolder = %s, want list.zip", got)
	}
	if got := f.EntryFolder("sub/nested.inp", rec); got != "nested.zip" {
		t.Fatalf("EntryFolder nested = %s, want nested.zip", got)
	}
}

func TestEntryFolderWithFolders(t *testing.T) {
	p := buildZip(t, "test.inpx", map[string]string{
		"structure.info": "AUTHOR;TITLE;FILE;EXT;DEL;FOLDER",
		"list.inp":       "x",
	})
	f, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rec := f.ParseLine([]byte("a\x04t\x04file\x04fb2\x040\x04MyFolder"))
	if rec.Get(FieldFolder) != "MyFolder" {
		t.Fatalf("FOLDER = %s", rec.Get(FieldFolder))
	}
	if got := f.EntryFolder("list.inp", rec); got != "MyFolder" {
		t.Fatalf("EntryFolder = %s, want MyFolder", got)
	}
}

func TestInpEntries(t *testing.T) {
	p := buildZip(t, "test.inpx", map[string]string{
		"a.txt":     "x",
		"list.inp":  "x",
		"other.INP": "x",
	})
	f, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	entries, err := f.InpEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %v, want 2 (.inp and .INP)", entries)
	}
}

func validInpLine(title, file string) string {
	return strings.Join([]string{"Author", "genre", title, "", "0", file, "1024", "", "0", "fb2", "2020-01-01", "ru"}, "\x04")
}

func TestParseEntrySkipsOverlongLine(t *testing.T) {
	f, err := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	content := validInpLine("Title 1", "book1") + "\n" +
		strings.Repeat("x", maxInpLine+1) + "\n" +
		validInpLine("Title 2", "book2") // без завершающего \n
	recs, skipped, err := f.ParseEntryWithSkipped(strings.NewReader(content))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1", skipped)
	}
	if len(recs) != 2 || recs[0].Get(FieldTitle) != "Title 1" || recs[1].Get(FieldTitle) != "Title 2" {
		t.Errorf("recs = %+v, want records before and after the overlong line", recs)
	}
}

type errReader struct {
	data []byte
	err  error
}

func (r *errReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

func TestParseEntryIOErrorPartial(t *testing.T) {
	f, err := Open(buildZip(t, "test.inpx", map[string]string{"list.inp": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rc := &errReader{
		data: []byte(validInpLine("Title 1", "book1") + "\n"),
		err:  io.ErrUnexpectedEOF,
	}
	recs, _, err := f.ParseEntryWithSkipped(rc)
	if err == nil {
		t.Fatal("parse: want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("parse err = %v, want io.ErrUnexpectedEOF", err)
	}
	if len(recs) != 1 || recs[0].Get(FieldTitle) != "Title 1" {
		t.Errorf("recs = %+v, want partial records before the error", recs)
	}
}
