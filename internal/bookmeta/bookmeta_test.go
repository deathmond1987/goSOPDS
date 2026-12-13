package bookmeta

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFB2Fixture(t *testing.T) {
	m, err := Parse(loadFixture(t, "262001.fb2"), "262001.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "The Sanctuary Sparrow" {
		t.Errorf("title: %q", m.Title)
	}
	if len(m.Authors) != 1 || m.Authors[0].Name != "Ellis Peters" {
		t.Errorf("authors: %+v", m.Authors)
	}
	if len(m.Tags) != 1 || m.Tags[0] != "antique" {
		t.Errorf("tags: %v", m.Tags)
	}
	if m.LanguageCode != "en" || m.DocDate != "30.1.2011" || m.Format != "fb2" {
		t.Errorf("lang/date/fmt: %q %q %q", m.LanguageCode, m.DocDate, m.Format)
	}
	n := Normalize(m, nil)
	if len(n.Authors) != 1 || n.Authors[0] != "Peters Ellis" {
		t.Errorf("normalized authors: %v", n.Authors)
	}
	if len(n.Genres) != 1 || n.Genres[0] != "antique" {
		t.Errorf("normalized genres: %v", n.Genres)
	}
}

func TestFB2Bad(t *testing.T) {
	if _, err := Parse(loadFixture(t, "badfile.fb2"), "badfile.fb2"); err == nil {
		t.Fatal("expected error for badfile.fb2")
	}
}

func TestFB2Windows1251(t *testing.T) {
	m, err := Parse(loadFixture(t, "cp1251.fb2"), "cp1251.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Привет, мир" {
		t.Errorf("title: %q", m.Title)
	}
	if len(m.Authors) != 1 || m.Authors[0].Name != "Иван Петров" {
		t.Errorf("authors: %+v", m.Authors)
	}
	if len(m.Tags) != 1 || m.Tags[0] != "hb_proza" {
		t.Errorf("tags: %v", m.Tags)
	}
	if m.Format != "fb2" {
		t.Errorf("format: %q", m.Format)
	}
	if m.DocDate != "2020-01-02" {
		t.Errorf("docdate: %q", m.DocDate)
	}
}

func TestEPUBFixture(t *testing.T) {
	m, err := Parse(loadFixture(t, "mirer.epub"), "mirer.epub")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "У меня девять жизней (шф (продолжатели))" {
		t.Errorf("title: %q", m.Title)
	}
	if len(m.Authors) != 1 || m.Tags[0] != "sf" || m.LanguageCode != "ru" || m.DocDate != "2015" {
		t.Errorf("meta: %+v", m)
	}
	if m.Series == nil || m.Series.Title != "ШФ (продолжатели)" {
		t.Errorf("series: %+v", m.Series)
	}
	if m.Description != "Собрание произведений. Том 2" {
		t.Errorf("desc: %q", m.Description)
	}
	n := Normalize(m, map[string]string{"RU": "Russian"})
	if n.Lang != "Russian" {
		t.Errorf("lang: %q", n.Lang)
	}
	if len(n.Authors) != 1 || n.Authors[0] != "Мирер Александр" {
		t.Errorf("authors: %v", n.Authors)
	}
	if !n.HasSeries || n.SeriesIndex != 0 {
		t.Errorf("series norm: %+v", n)
	}
}

func TestMOBIFixture(t *testing.T) {
	data := loadFixture(t, "robin_cook.mobi")
	m, err := Parse(data, "robin_cook.mobi")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Vector" {
		t.Errorf("title: %q", m.Title)
	}
	if len(m.Authors) != 1 || m.Authors[0].Name != "Robin Cook" {
		t.Errorf("authors: %+v", m.Authors)
	}
	if m.DocDate != "2011-11-20" {
		t.Errorf("docdate: %q", m.DocDate)
	}
	if len(m.Tags) != 0 || m.Description != "" {
		t.Errorf("expected empty tags/desc (as-is quirk): %+v", m)
	}
	mf, err := OpenMobi(data)
	if err != nil {
		t.Fatal(err)
	}
	c, err := mf.Cover()
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 37293 {
		t.Errorf("cover len: %d", len(c))
	}
	n := Normalize(m, nil)
	if len(n.Authors) != 1 || n.Authors[0] != "Cook Robin" {
		t.Errorf("normalized authors: %v", n.Authors)
	}
}

func palmDocHeader(name string, numRecords int) []byte {
	h := make([]byte, 78)
	copy(h[0:32], name)
	copy(h[60:64], "BOOK")
	copy(h[64:68], "MOBI")
	binary.BigEndian.PutUint16(h[76:78], uint16(numRecords))
	return h
}

func TestOpenMobiClampsEndOffsetBeyondEOF(t *testing.T) {
	record0 := make([]byte, 200)
	copy(record0[16:20], "MOBI")
	const off0 = 94
	data := palmDocHeader("t", 2)
	offs := make([]byte, 16)
	binary.BigEndian.PutUint32(offs[0:4], off0)
	binary.BigEndian.PutUint32(offs[8:12], 0xFFFFFFFF)
	data = append(data, offs...)
	data = append(data, record0...)
	mf, err := OpenMobi(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.record0) != len(data)-off0 {
		t.Errorf("record0 len: %d, want %d", len(mf.record0), len(data)-off0)
	}
}

func TestMobiCoverClampsEndOffsetBeyondEOF(t *testing.T) {
	record0 := make([]byte, 272)
	copy(record0[16:20], "MOBI")
	binary.BigEndian.PutUint32(record0[20:24], 0xE8)
	binary.BigEndian.PutUint32(record0[104:108], 6)
	binary.BigEndian.PutUint32(record0[128:132], 0x40)
	addr := 0x10 + 0xE8
	copy(record0[addr:addr+4], "EXTH")
	binary.BigEndian.PutUint32(record0[addr+8:addr+12], 1)
	binary.BigEndian.PutUint32(record0[addr+12:addr+16], 201)
	binary.BigEndian.PutUint32(record0[addr+16:addr+20], 12)
	binary.BigEndian.PutUint32(record0[addr+20:addr+24], 1)
	data := palmDocHeader("t", 3)
	offs := make([]byte, 24)
	binary.BigEndian.PutUint32(offs[0:4], 102)
	binary.BigEndian.PutUint32(offs[8:12], 374)
	binary.BigEndian.PutUint32(offs[16:20], 0xFFFFFFFF)
	data = append(data, offs...)
	data = append(data, record0...)
	tail := []byte("COVERDATA!")
	data = append(data, tail...)
	mf, err := OpenMobi(data)
	if err != nil {
		t.Fatal(err)
	}
	c, err := mf.Cover()
	if err != nil {
		t.Fatal(err)
	}
	if string(c) != string(tail) {
		t.Errorf("cover: %q, want %q", c, tail)
	}
}

func TestOpenMobiFirstOffsetBeyondEOF(t *testing.T) {
	data := palmDocHeader("t", 2)
	offs := make([]byte, 16)
	binary.BigEndian.PutUint32(offs[0:4], 0xFFFFFFFF)
	binary.BigEndian.PutUint32(offs[8:12], 0xFFFFFFFF)
	data = append(data, offs...)
	data = append(data, make([]byte, 100)...)
	if _, err := OpenMobi(data); err == nil {
		t.Fatal("expected error for out-of-range offset")
	}
}

func TestNormalizeAuthorComma(t *testing.T) {
	m := &Meta{Name: "b.fb2", Title: "T", Authors: []Author{{Name: "Smith, John"}}}
	n := Normalize(m, nil)
	if len(n.Authors) != 1 || n.Authors[0] != "Smith, John" {
		t.Errorf("comma author changed: %v", n.Authors)
	}
}

func TestParseDummy(t *testing.T) {
	m, err := Parse([]byte("%PDF-1.4"), "book.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "book.pdf" || m.Format != "pdf" {
		t.Errorf("dummy: %+v", m)
	}
}

func TestParseUnsupported(t *testing.T) {
	if _, err := Parse([]byte("x"), "book.xyz"); err == nil {
		t.Fatal("expected error")
	}
}
