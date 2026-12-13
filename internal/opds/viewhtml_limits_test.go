package opds

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const limitsFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.org/xml/fictionbook" xmlns:xlink="http://www.w3.org/1999/xlink">
<description><title-info><book-title>Тест</book-title></title-info></description>
<body><section><title><p>Глава</p></title><p>Текст</p></section></body>
</FictionBook>`

func TestViewHTMLUnavailableBook(t *testing.T) {
	s, lib, st := newViewTestServer(t)
	if err := os.WriteFile(filepath.Join(lib, "book.fb2"), []byte(limitsFB2), 0o644); err != nil {
		t.Fatal(err)
	}
	seedViewBook(t, st, 7, "book.fb2", ".", "fb2", store.CatNormal)

	w := httptest.NewRecorder()
	s.handleViewHTML(w, httptest.NewRequest("GET", "/opds/view_html/7/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("available book code = %d", w.Code)
	}

	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 7)
		if !ok {
			t.Fatal("book 7 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.handleViewHTML(w, httptest.NewRequest("GET", "/opds/view_html/7/", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unavailable book code = %d", w.Code)
	}
}

func TestFB2TreeDepthLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(xssFB2Header)
	b.WriteString("<description><title-info><book-title>Тест</book-title></title-info></description>\n<body>")
	for i := 0; i < 5000; i++ {
		b.WriteString("<section><title><p>д</p></title>")
	}
	b.WriteString("<p>глубоко</p>")
	for i := 0; i < 5000; i++ {
		b.WriteString("</section>")
	}
	b.WriteString("</body></FictionBook>")

	page, err := fb2ToHTML([]byte(b.String()), "Тест")
	if err == nil {
		t.Fatal("deeply nested fb2 must be rejected")
	}
	if page != nil {
		t.Fatal("no page expected on depth error")
	}

	shallow, err := fb2ToHTML([]byte(limitsFB2), "Тест")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shallow), "Текст") {
		t.Fatal("normal book must still render")
	}
}

func TestViewHTMLRestoresFontSize(t *testing.T) {
	page, err := fb2ToHTML([]byte(limitsFB2), "Тест")
	if err != nil {
		t.Fatal(err)
	}
	body := string(page)
	if !strings.Contains(body, "localStorage.setItem('fb2font'") {
		t.Error("font size is not saved")
	}
	if !strings.Contains(body, "localStorage.getItem('fb2font')") {
		t.Error("saved font size is never read back")
	}
	if !strings.Contains(body, "document.body.style.fontSize=f+'px'") {
		t.Error("saved font size is not applied to the body")
	}
}
