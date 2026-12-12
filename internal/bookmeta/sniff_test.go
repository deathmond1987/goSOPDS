package bookmeta

import (
	"archive/zip"
	"bytes"
	"testing"
)

func zipBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestXMLRootTag(t *testing.T) {
	if got := xmlRootTag([]byte(`<FictionBook xmlns="urn:x"><body/></FictionBook>`)); got != "FictionBook" {
		t.Errorf("xmlRootTag = %q", got)
	}
	if got := xmlRootTag([]byte(`<?xml version="1.0"?><!-- c -->
<container><x/></container>`)); got != "container" {
		t.Errorf("xmlRootTag = %q", got)
	}
	if got := xmlRootTag(nil); got != "" {
		t.Errorf("empty input = %q", got)
	}
	if got := xmlRootTag([]byte("not xml at all")); got != "" {
		t.Errorf("garbage = %q", got)
	}
	if got := xmlRootTag([]byte("<a><b>")); got != "a" {
		t.Errorf("truncated = %q", got)
	}
}

func TestFB2ZipEntry(t *testing.T) {
	good := zipBytes(t, map[string]string{"book.fb2": `<FictionBook><body/></FictionBook>`})
	inner, ok := fb2ZipEntry(good)
	if !ok {
		t.Fatal("single-entry fb2 zip must be detected")
	}
	if xmlRootTag(inner) != "FictionBook" {
		t.Errorf("inner root = %q", xmlRootTag(inner))
	}

	if _, ok := fb2ZipEntry(zipBytes(t, map[string]string{
		"a.fb2": `<FictionBook/>`, "b.fb2": `<FictionBook/>`,
	})); ok {
		t.Error("multi-entry zip must not be treated as fb2")
	}
	if _, ok := fb2ZipEntry(zipBytes(t, map[string]string{"x.html": "<html/>"})); ok {
		t.Error("non-fb2 zip must not be detected")
	}
	if _, ok := fb2ZipEntry([]byte("plain bytes")); ok {
		t.Error("non-zip must not be detected")
	}
	if _, ok := fb2ZipEntry(nil); ok {
		t.Error("empty must not be detected")
	}
}

func TestIsEPUBFile(t *testing.T) {
	epub := zipBytes(t, map[string]string{
		"mimetype":               "application/epub+zip\n",
		"META-INF/container.xml": `<container/>`,
	})
	if !isEPUBFile(epub) {
		t.Error("epub zip must be detected")
	}
	if isEPUBFile(zipBytes(t, map[string]string{"mimetype": "application/zip"})) {
		t.Error("wrong mimetype must not be epub")
	}
	if isEPUBFile(zipBytes(t, map[string]string{"other.txt": "x"})) {
		t.Error("zip without mimetype must not be epub")
	}
	if isEPUBFile([]byte("plain")) {
		t.Error("non-zip must not be epub")
	}
}
