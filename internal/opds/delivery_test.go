package opds

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/config"
	"gosopds/internal/converter"
	"gosopds/internal/covers"
	"gosopds/internal/store"
)

const (
	plainContent   = "PLAIN-FB2-CONTENT-0123456789"
	zipFb2Content  = "ZIP-FB2-CONTENT-ABCDEFGHIJ"
	zipEpubContent = "ZIP-EPUB-CONTENT"
)

func seedDelivery(t *testing.T) (*store.Store, *Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "delivery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	tempDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root, "Lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Lib", "plain.fb2"), []byte(plainContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Books"), 0o755); err != nil {
		t.Fatal(err)
	}
	zf, err := os.Create(filepath.Join(root, "Books", "list.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w1, err := zw.Create("book2.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w1.Write([]byte(zipFb2Content)); err != nil {
		t.Fatal(err)
	}
	w2, err := zw.Create("book3.epub")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write([]byte(zipEpubContent)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	err = st.Update(func(tx *bolt.Tx) error {
		books := []store.Book{
			{UID: 1, Filename: "plain.fb2", Path: "Lib", Catalog: "Lib", Ext: "fb2", Title: "Простая книга", Docdate: "2020-01-01", LangCode: 1, Filesize: int64(len(plainContent)), CatType: store.CatNormal, Avail: 2, Registerdate: "2026-01-01T00:00:00Z"},
			{UID: 2, Filename: "book2.fb2", Path: "Books/list.zip", Catalog: "Books/list.zip", Ext: "fb2", Title: "Зип книга", Docdate: "2020-01-01", LangCode: 1, Filesize: int64(len(zipFb2Content)), CatType: store.CatZip, Avail: 2, Registerdate: "2026-01-01T00:00:00Z"},
			{UID: 3, Filename: "book2.fb2", Path: "Books/lib.inpx/list.inp/list.zip", Catalog: "Books/lib.inpx/list.inp", Ext: "fb2", Title: "Инпкс книга", Docdate: "2020-01-01", LangCode: 1, Filesize: int64(len(zipFb2Content)), CatType: store.CatInp, Avail: 2, Registerdate: "2026-01-01T00:00:00Z"},
			{UID: 4, Filename: "book3.epub", Path: "Books/list.zip", Catalog: "Books/list.zip", Ext: "epub", Title: "Зип епуб", Docdate: "2020-01-01", LangCode: 1, Filesize: int64(len(zipEpubContent)), CatType: store.CatZip, Avail: 2, Registerdate: "2026-01-01T00:00:00Z"},
		}
		for _, b := range books {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	setSetting(t, st, "GOSOPDS_AUTH", "false")
	cfg := config.Config{DataDir: t.TempDir(), RootLib: root, TempDir: tempDir}
	cv := covers.NewCache(st, cfg)
	return st, NewServer(st, cv, cfg)
}

func setSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: "2026-01-01T00:00:00Z"})
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// partialConverter writes content and then fails, mimicking a converter that
// leaves a truncated output behind.
type partialConverter struct{ content []byte }

func (p partialConverter) Convert(_ context.Context, _, outPath, _ string) error {
	if err := os.WriteFile(outPath, p.content, 0o644); err != nil {
		return err
	}
	return errors.New("boom")
}

// blockingConverter never returns before its context is done.
type blockingConverter struct{}

func (blockingConverter) Convert(ctx context.Context, _, _, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestTranslitAndToASCII(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Мастер и Маргарита", "Master_i_Margarita"},
		{"объявление", "objavlenie"},
		{"журнал", "zhurnal"},
		{"Щелкунчик", "Schelkunchik"},
		{"a b: c", "a_b__c"},
		{"№5", "N5"},
		{"plain.fb2", "plain.fb2"},
	}
	for _, c := range cases {
		if got := translit(c.in); got != c.want {
			t.Errorf("translit(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := toASCII("café"); got != "caf?" {
		t.Errorf("toASCII = %q", got)
	}
}

func TestMimeFor(t *testing.T) {
	cases := map[string]string{
		"fb2":   "application/fb2+xml",
		"epub":  "application/epub+zip",
		"epub3": "application/epub+zip",
		"kfx":   "application/vnd.amazon.kfx",
		"mobi":  "application/octet-stream",
		"pdf":   "application/pdf",
		"doc":   "application/msword",
		"txt":   "text/plain",
		"xyz":   "application/octet-stream",
	}
	for ext, want := range cases {
		if got := mimeFor(ext); got != want {
			t.Errorf("mimeFor(%q) = %q, want %q", ext, got, want)
		}
	}
	if got := zipMimeFor(mimeFB2); got != mimeFB2Zip {
		t.Errorf("zipMimeFor(fb2) = %q", got)
	}
	if got := zipMimeFor("application/pdf"); got != "application/pdf+zip" {
		t.Errorf("zipMimeFor(pdf) = %q", got)
	}
}

func TestDownloadPlain(t *testing.T) {
	_, srv := seedDelivery(t)
	w := doGet(t, srv, "/opds/v2/download/1/0/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Body.String() != plainContent {
		t.Fatalf("body = %q", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, mimeFB2) {
		t.Fatalf("content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="Prostaja_kniga.fb2"` {
		t.Fatalf("content-disposition = %q", cd)
	}
}

func TestDownloadRange(t *testing.T) {
	_, srv := seedDelivery(t)
	req := httptest.NewRequest("GET", "/opds/v2/download/1/0/", nil)
	req.Header.Set("Range", "bytes=6-9")
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Body.String() != "FB2-" {
		t.Fatalf("body = %q", w.Body.String())
	}
	if cr := w.Header().Get("Content-Range"); cr != "bytes 6-9/28" {
		t.Fatalf("content-range = %q", cr)
	}
}

func TestDownloadRangeFromArchive(t *testing.T) {
	_, srv := seedDelivery(t)
	req := httptest.NewRequest("GET", "/opds/v2/download/2/0/", nil)
	req.Header.Set("Range", "bytes=0-3")
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Body.String() != "ZIP-" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

func TestDownloadZipFlag(t *testing.T) {
	_, srv := seedDelivery(t)
	w := doGet(t, srv, "/opds/v2/download/1/1/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, mimeFB2Zip) {
		t.Fatalf("content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="Prostaja_kniga.fb2.zip"` {
		t.Fatalf("content-disposition = %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "Prostaja_kniga.fb2" {
		t.Fatalf("zip entries = %+v", zr.File)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != plainContent {
		t.Fatalf("zip entry body = %q", string(data))
	}
}

func TestDownloadArchiveAndInp(t *testing.T) {
	_, srv := seedDelivery(t)
	for _, uid := range []string{"2", "3"} {
		w := doGet(t, srv, "/opds/v2/download/"+uid+"/0/")
		if w.Code != http.StatusOK {
			t.Fatalf("uid %s: code = %d", uid, w.Code)
		}
		if w.Body.String() != zipFb2Content {
			t.Fatalf("uid %s: body = %q", uid, w.Body.String())
		}
	}
	w := doGet(t, srv, "/opds/v2/download/99/0/")
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown uid code = %d", w.Code)
	}
}

func TestDownloadRouting(t *testing.T) {
	_, srv := seedDelivery(t)
	if w := doGet(t, srv, "/opds/v2/download/1/5/"); w.Code != http.StatusNotFound {
		t.Fatalf("bad flag code = %d", w.Code)
	}
	if w := doGet(t, srv, "/opds/v2/download/1/"); w.Code != http.StatusNotFound {
		t.Fatalf("missing flag code = %d", w.Code)
	}
	req := httptest.NewRequest("GET", "/opds/download/1/0/", nil)
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusMovedPermanently {
		t.Fatalf("legacy code = %d", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/opds/v2/download/1/0/" {
		t.Fatalf("legacy location = %q", loc)
	}
}

func TestDownloadFilenameSetting(t *testing.T) {
	st, srv := seedDelivery(t)
	setSetting(t, st, "GOSOPDS_TITLE_AS_FILENAME", "false")
	w := doGet(t, srv, "/opds/v2/download/1/0/")
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="plain.fb2"` {
		t.Fatalf("content-disposition = %q", cd)
	}
}

func TestBookEntryDeliveryLinks(t *testing.T) {
	_, srv := seedDelivery(t)
	var fb2, epub Entry
	srv.st.View(func(tx *bolt.Tx) error {
		b1, _ := store.GetBook(tx, 1)
		b4, _ := store.GetBook(tx, 4)
		ds := loadDeliverySettings(srv.st)
		fb2 = srv.bookEntry(tx, b1, ds)
		epub = srv.bookEntry(tx, b4, ds)
		return nil
	})
	if fb2.Alternate != "/opds/v2/download/1/0/" {
		t.Fatalf("alternate = %q", fb2.Alternate)
	}
	var acq0, acq1 string
	for _, l := range fb2.Links {
		if l.Rel == relAcqOpenAccess && l.Href == "/opds/v2/download/1/0/" {
			acq0 = l.Type
		}
		if l.Rel == relAcqOpenAccess && l.Href == "/opds/v2/download/1/1/" {
			acq1 = l.Type
		}
	}
	if acq0 != mimeFB2 || acq1 != mimeFB2Zip {
		t.Fatalf("fb2 acq links = %q / %q", acq0, acq1)
	}
	for _, l := range epub.Links {
		if l.Href == "/opds/v2/download/4/1/" {
			t.Fatalf("epub must not announce zip link: %+v", l)
		}
		if l.Rel == relAcqOpenAccess && l.Href == "/opds/v2/download/4/0/" && l.Type != mimeEPUB {
			t.Fatalf("epub acq type = %q", l.Type)
		}
		if strings.HasPrefix(l.Href, "/opds/v2/convert/") {
			t.Fatalf("epub must not announce convert link: %+v", l)
		}
	}
	var convEpub, convEPUB3, convKFX bool
	srv.st.View(func(tx *bolt.Tx) error {
		b1, _ := store.GetBook(tx, 1)
		ds := loadDeliverySettings(srv.st)
		e := srv.bookEntry(tx, b1, ds)
		for _, l := range e.Links {
			if l.Href == "/opds/v2/convert/1/epub/" && l.Type == mimeEPUB {
				convEpub = true
			}
			if l.Href == "/opds/v2/convert/1/epub3/" && l.Type == mimeEPUB {
				convEPUB3 = true
			}
			if l.Href == "/opds/v2/convert/1/kfx/" && l.Type == mimeKFX {
				convKFX = true
			}
		}
		return nil
	})
	if !convEpub || !convEPUB3 || !convKFX {
		t.Fatalf("convert links epub=%v epub3=%v kfx=%v", convEpub, convEPUB3, convKFX)
	}
}

func TestConvertOK(t *testing.T) {
	_, srv := seedDelivery(t)
	fc := &converter.FakeConverter{Content: []byte("CONVERTED-EPUB")}
	srv.conv = fc
	w := doGet(t, srv, "/opds/v2/convert/1/epub/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body: %s", w.Code, w.Body.String())
	}
	if w.Body.String() != "CONVERTED-EPUB" {
		t.Fatalf("body = %q", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, mimeEPUB) {
		t.Fatalf("content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="Prostaja_kniga.epub"` {
		t.Fatalf("content-disposition = %q", cd)
	}
	calls := fc.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	if calls[0].Format != converter.FormatEPUB {
		t.Fatalf("format = %q", calls[0].Format)
	}
	if !strings.HasSuffix(calls[0].Src, ".fb2") {
		t.Fatalf("src = %q", calls[0].Src)
	}
	if !strings.HasSuffix(calls[0].OutPath, ".epub") {
		t.Fatalf("out = %q", calls[0].OutPath)
	}
}

func TestConvertFromArchive(t *testing.T) {
	_, srv := seedDelivery(t)
	fc := &converter.FakeConverter{Content: []byte(zipFb2Content)}
	srv.conv = fc
	w := doGet(t, srv, "/opds/v2/convert/2/epub/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Body.String() != zipFb2Content {
		t.Fatalf("body = %q", w.Body.String())
	}
	calls := fc.Calls()
	if len(calls) != 1 || !strings.HasSuffix(calls[0].Src, ".fb2") {
		t.Fatalf("archive source must keep .fb2 extension: %+v", calls)
	}
}

func TestConvertEPUB3AndKFX(t *testing.T) {
	for _, tc := range []struct {
		ctype  string
		format string
		mime   string
	}{
		{"epub3", converter.FormatEPUB3, mimeEPUB},
		{"kfx", converter.FormatKFX, mimeKFX},
	} {
		t.Run(tc.ctype, func(t *testing.T) {
			_, srv := seedDelivery(t)
			fc := &converter.FakeConverter{Content: []byte("CONVERTED-OUT")}
			srv.conv = fc
			w := doGet(t, srv, "/opds/v2/convert/1/"+tc.ctype+"/")
			if w.Code != http.StatusOK {
				t.Fatalf("code = %d body: %s", w.Code, w.Body.String())
			}
			if w.Body.String() != "CONVERTED-OUT" {
				t.Fatalf("body = %q", w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.mime) {
				t.Fatalf("content-type = %q", ct)
			}
			wantName := `attachment; filename="Prostaja_kniga.` + tc.ctype + `"`
			if cd := w.Header().Get("Content-Disposition"); cd != wantName {
				t.Fatalf("content-disposition = %q", cd)
			}
			calls := fc.Calls()
			if len(calls) != 1 || calls[0].Format != tc.format {
				t.Fatalf("calls = %+v", calls)
			}
		})
	}
}

func TestConvertMOBIRejected(t *testing.T) {
	_, srv := seedDelivery(t)
	srv.conv = &converter.FakeConverter{Content: []byte("x")}
	if w := doGet(t, srv, "/opds/v2/convert/1/mobi/"); w.Code != http.StatusNotFound {
		t.Fatalf("mobi code = %d", w.Code)
	}
}

func TestConvertFailures(t *testing.T) {
	_, srv := seedDelivery(t)
	srv.conv = partialConverter{}
	if w := doGet(t, srv, "/opds/v2/convert/1/epub/"); w.Code != http.StatusNotFound {
		t.Fatalf("failing converter code = %d", w.Code)
	}
	srv.conv = &converter.FakeConverter{}
	if w := doGet(t, srv, "/opds/v2/convert/4/epub/"); w.Code != http.StatusNotFound {
		t.Fatalf("non-fb2 code = %d", w.Code)
	}
	if w := doGet(t, srv, "/opds/v2/convert/1/xml/"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown type code = %d", w.Code)
	}
	if w := doGet(t, srv, "/opds/v2/convert/99/epub/"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown uid code = %d", w.Code)
	}
}

func TestDeliveryRejectsUnavailableBook(t *testing.T) {
	st, srv := seedDelivery(t)
	setSetting(t, st, "GOSOPDS_AUTH", "true")
	srv.conv = &converter.FakeConverter{Content: []byte("x")}
	if _, err := auth.EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 1)
		if !ok {
			t.Fatal("book 1 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	hdr := map[string]string{"Authorization": basicHeader("reader:secret1")}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/download/1/0/", hdr, nil); w.Code != http.StatusNotFound {
		t.Fatalf("download code = %d", w.Code)
	}
	if _, ok := auth.ShelfGet(st, "reader", 1); ok {
		t.Fatal("shelf polluted by unavailable book on download")
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/convert/1/epub/", hdr, nil); w.Code != http.StatusNotFound {
		t.Fatalf("convert code = %d", w.Code)
	}
	if _, ok := auth.ShelfGet(st, "reader", 1); ok {
		t.Fatal("shelf polluted by unavailable book on convert")
	}
}

func TestConvertRejectsPartialOutputOnConverterFailure(t *testing.T) {
	_, srv := seedDelivery(t)
	srv.conv = partialConverter{content: []byte("PARTIAL-EPUB")}
	w := doGet(t, srv, "/opds/v2/convert/1/epub/")
	if w.Code != http.StatusNotFound {
		t.Fatalf("code = %d body = %q", w.Code, w.Body.String())
	}
}

func TestConvertTimeout(t *testing.T) {
	_, srv := seedDelivery(t)
	srv.conv = blockingConverter{}
	old := convertTimeout
	convertTimeout = 50 * time.Millisecond
	t.Cleanup(func() { convertTimeout = old })
	w := doGet(t, srv, "/opds/v2/convert/1/epub/")
	if w.Code != http.StatusNotFound {
		t.Fatalf("code = %d body = %q", w.Code, w.Body.String())
	}
	if len(srv.convSem) != 0 {
		t.Fatal("conversion slot leaked after timeout")
	}
}

func TestConvertConcurrencyLimit(t *testing.T) {
	_, srv := seedDelivery(t)
	srv.conv = &converter.FakeConverter{Content: []byte("CONVERTED-EPUB")}
	srv.convSem <- struct{}{}
	srv.convSem <- struct{}{}
	if w := doGet(t, srv, "/opds/v2/convert/1/epub/"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("saturated code = %d", w.Code)
	}
	if len(srv.convSem) != 2 {
		t.Fatal("saturated request consumed a conversion slot")
	}
	<-srv.convSem
	w := doGet(t, srv, "/opds/v2/convert/1/epub/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %q", w.Code, w.Body.String())
	}
	if len(srv.convSem) != 1 {
		t.Fatal("conversion slot not released")
	}
	<-srv.convSem
	if len(srv.convSem) != 0 {
		t.Fatal("conversion slot leaked")
	}
}

func TestThumbUnavailableBook(t *testing.T) {
	st, srv := seedDelivery(t)
	if w := doGet(t, srv, "/thumb/1"); w.Code != http.StatusOK {
		t.Fatalf("available thumb code = %d", w.Code)
	}
	err := st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 1)
		if !ok {
			t.Fatal("book 1 missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := doGet(t, srv, "/thumb/1"); w.Code != http.StatusNotFound {
		t.Fatalf("thumb code = %d", w.Code)
	}
	if w := doGet(t, srv, "/cover/1"); w.Code != http.StatusNotFound {
		t.Fatalf("cover code = %d", w.Code)
	}
	if w := doGet(t, srv, "/opds/v2/thumb/1/"); w.Code != http.StatusNotFound {
		t.Fatalf("feed thumb code = %d", w.Code)
	}
}

func TestLoadDeliverySettingsAppliesAllKeys(t *testing.T) {
	st, _ := seedDelivery(t)
	ds := loadDeliverySettings(st)
	if !ds.titleAsFilename {
		t.Fatalf("defaults: %+v", ds)
	}
	setSetting(t, st, "GOSOPDS_TITLE_AS_FILENAME", "off")
	ds = loadDeliverySettings(st)
	if ds.titleAsFilename {
		t.Fatalf("overrides: %+v", ds)
	}
}

func TestDownloadZipEntrySizeLimit(t *testing.T) {
	_, srv := seedDelivery(t)
	old := maxExtractEntrySize
	t.Cleanup(func() { maxExtractEntrySize = old })

	maxExtractEntrySize = 8
	if w := doGet(t, srv, "/opds/v2/download/2/0/"); w.Code != http.StatusNotFound {
		t.Fatalf("oversized entry code = %d", w.Code)
	}
	maxExtractEntrySize = int64(len(zipFb2Content)) + 1
	w := doGet(t, srv, "/opds/v2/download/2/0/")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %q", w.Code, w.Body.String())
	}
	if w.Body.String() != zipFb2Content {
		t.Fatalf("body = %q", w.Body.String())
	}
}
