package opds

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func newViewTestServer(t *testing.T) (*Server, string, *store.Store) {
	t.Helper()
	lib := t.TempDir()
	data := t.TempDir()
	cfg := config.Config{DataDir: data, RootLib: lib, TempDir: data}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return NewServer(st, nil, cfg), lib, st
}

func seedViewBook(t *testing.T, st *store.Store, uid uint64, filename, path, ext string, catType int) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		return store.PutBook(tx, store.Book{
			UID: uid, Filename: filename, Path: path, Catalog: path,
			Ext: ext, Title: "T-" + filename, Avail: 2, CatType: catType,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestViewHTMLFB2(t *testing.T) {
	s, lib, st := newViewTestServer(t)
	src, err := os.ReadFile("../bookmeta/testdata/262001.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "262001.fb2"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	seedViewBook(t, st, 42, "262001.fb2", ".", "fb2", store.CatNormal)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/42/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code: %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("content-type: %s", ct)
	}
	body := rr.Body.String()
	for _, want := range []string{"The Sanctuary Sparrow", "Ellis Peters", "antique", "<style>", "30.1.2011", "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestViewHTMLWindows1251(t *testing.T) {
	s, lib, st := newViewTestServer(t)
	src, err := os.ReadFile("../bookmeta/testdata/cp1251.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "cp1251.fb2"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	seedViewBook(t, st, 46, "cp1251.fb2", ".", "fb2", store.CatNormal)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/46/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code: %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"Привет, мир", "Иван Петров", "Глава первая", "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestViewHTMLZipBook(t *testing.T) {
	s, lib, st := newViewTestServer(t)
	src, err := os.ReadFile("../bookmeta/testdata/books.zip")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "books.zip"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	seedViewBook(t, st, 44, "539603.fb2", "books.zip", "fb2", store.CatZip)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/44/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code: %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "Любовь в жизни Обломова") {
		t.Error("zip entry content missing")
	}
}

func TestViewHTMLNonFB2(t *testing.T) {
	s, _, st := newViewTestServer(t)
	seedViewBook(t, st, 43, "x.epub", ".", "epub", store.CatNormal)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/43/", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("code: %d", rr.Code)
	}
}

func TestViewHTMLMissingBook(t *testing.T) {
	s, _, _ := newViewTestServer(t)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/99/", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("code: %d", rr.Code)
	}
}

func TestViewHTMLBadUID(t *testing.T) {
	s, _, _ := newViewTestServer(t)
	rr := httptest.NewRecorder()
	s.handleViewHTML(rr, httptest.NewRequest("GET", "/opds/view_html/abc/", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("code: %d", rr.Code)
	}
}
