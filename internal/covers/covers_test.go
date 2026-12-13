package covers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x % 251), uint8(y % 251), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func makeFB2(coverID, coverB64, bodyB64 string) []byte {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	sb.WriteString(`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.1" xmlns:xlink="http://www.w3.org/1999/xlink">`)
	sb.WriteString(`<description><title-info><book-title>Test</book-title>`)
	if coverID != "" {
		sb.WriteString(`<coverpage><image xlink:href="#` + coverID + `"/></coverpage>`)
	}
	sb.WriteString(`</title-info></description><body>`)
	if bodyB64 != "" {
		sb.WriteString(`<image xlink:href="#bodyimg"/><section><p>Hello</p></section>`)
	}
	sb.WriteString(`</body><binaries>`)
	if coverID != "" {
		sb.WriteString(`<binary id="` + coverID + `" content-type="image/jpeg">`)
		sb.WriteString(coverB64)
		sb.WriteString(`</binary>`)
	}
	if bodyB64 != "" {
		sb.WriteString(`<binary id="bodyimg" content-type="image/jpeg">`)
		sb.WriteString(bodyB64)
		sb.WriteString(`</binary>`)
	}
	sb.WriteString(`</binaries></FictionBook>`)
	return []byte(sb.String())
}

const containerXML = `<?xml version="1.0" encoding="UTF-8"?>` +
	`<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">` +
	`<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>` +
	`</rootfiles></container>`

const opfCoverImage = `<?xml version="1.0"?>` +
	`<package xmlns="http://www.idpf.org/2007/opf" version="3.0">` +
	`<metadata><title>Test</title></metadata>` +
	`<manifest><item id="c1" href="cover.jpg" media-type="image/jpeg" properties="cover-image"/>` +
	`<item id="t1" href="title.xhtml" media-type="application/xhtml+xml"/></manifest>` +
	`</package>`

const opfMetaCover = `<?xml version="1.0"?>` +
	`<package xmlns="http://www.idpf.org/2007/opf" version="2.0">` +
	`<metadata><meta name="cover" content="coverimg"/><title>Test</title></metadata>` +
	`<manifest><item id="coverimg" href="cover.jpg" media-type="image/jpeg"/></manifest>` +
	`</package>`

const opfGuideCover = `<?xml version="1.0"?>` +
	`<package xmlns="http://www.idpf.org/2007/opf" version="2.0">` +
	`<metadata><title>Test</title></metadata>` +
	`<manifest><item id="img1" href="cover.jpg" media-type="image/jpeg"/></manifest>` +
	`<guide><reference type="other.ms-coverimage-standard" title="Cover" href="cover.jpg"/></guide>` +
	`</package>`

const opfNoCover = `<?xml version="1.0"?>` +
	`<package xmlns="http://www.idpf.org/2007/opf" version="2.0">` +
	`<metadata><title>Test</title></metadata>` +
	`<manifest><item id="img1" href="cover.jpg" media-type="image/jpeg"/></manifest>` +
	`</package>`

func makeEPUB(t *testing.T, opfXML, coverName string, coverData []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("mimetype")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("application/epub+zip"))
	w, err = zw.Create("META-INF/container.xml")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(containerXML))
	w, err = zw.Create("OEBPS/content.opf")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(opfXML))
	w, err = zw.Create("OEBPS/" + coverName)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(coverData)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFB2CoverPage(t *testing.T) {
	src := makeJPEG(t, 400, 300)
	data := makeFB2("img0", b64(src), "")
	got, err := fb2Cover(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatalf("cover mismatch: %d bytes", len(got))
	}
}

func TestFB2BodyFallback(t *testing.T) {
	src := makeJPEG(t, 200, 200)
	data := makeFB2("", "", b64(src))
	got, err := fb2Cover(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("body fallback cover mismatch")
	}
}

func TestFB2NoCover(t *testing.T) {
	data := makeFB2("", "", "")
	got, err := fb2Cover(data)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("expected nil cover")
	}
}

func TestEPUBCoverImageProperty(t *testing.T) {
	src := makeJPEG(t, 500, 500)
	data := makeEPUB(t, opfCoverImage, "cover.jpg", src)
	got, err := epubCover(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("cover-image property mismatch")
	}
}

func TestEPUBMetaCover(t *testing.T) {
	src := makeJPEG(t, 300, 300)
	data := makeEPUB(t, opfMetaCover, "cover.jpg", src)
	got, err := epubCover(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("meta cover mismatch")
	}
}

func TestEPUBGuideCover(t *testing.T) {
	src := makeJPEG(t, 300, 300)
	data := makeEPUB(t, opfGuideCover, "cover.jpg", src)
	got, err := epubCover(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("guide cover mismatch")
	}
}

func TestEPUBNoCover(t *testing.T) {
	data := makeEPUB(t, opfNoCover, "cover.jpg", makeJPEG(t, 100, 100))
	got, err := epubCover(data)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("expected nil cover")
	}
}

func TestExtractZipInner(t *testing.T) {
	src := makeJPEG(t, 300, 300)
	fb2 := makeFB2("img0", b64(src), "")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("inner.fb2")
	w.Write(fb2)
	zw.Close()
	got, err := Extract(buf.Bytes(), "book.zip")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("zip inner cover mismatch")
	}
	got, err = Extract(buf.Bytes(), "book.mobi")
	if err != nil || got != nil {
		t.Fatal("mobi should be skipped until iteration 11")
	}
}

func TestResizeLimits(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	out := resize(img, thumbSize)
	if out.Bounds().Dx() != 300 || out.Bounds().Dy() != 200 {
		t.Fatalf("got %dx%d", out.Bounds().Dx(), out.Bounds().Dy())
	}
	small := image.NewRGBA(image.Rect(0, 0, 100, 100))
	if resize(small, thumbSize) != small {
		t.Fatal("small image must not be upscaled")
	}
}

func TestEncodeThumbJpeg(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	data, err := encodeThumb(img, thumbSize, jpegQuality)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" || cfg.Width != 300 || cfg.Height != 225 {
		t.Fatalf("got %s %dx%d", format, cfg.Width, cfg.Height)
	}
}

func testConfig(dataDir, rootLib string) config.Config {
	return config.Config{
		DataDir:          dataDir,
		RootLib:          rootLib,
		CoverCacheMB:     512,
		CoverExtractConc: 2,
	}
}

func putTestBook(t *testing.T, st *store.Store, b store.Book) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeZipWithEntry(t *testing.T, path, entryName string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	w, err := zw.Create(entryName)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func newTestStore(t *testing.T, dataDir string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCacheHitWithoutArchive(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")
	cover := makeJPEG(t, 500, 400)
	fb2 := makeFB2("img0", b64(cover), "")
	zipPath := filepath.Join(rootLib, "Books", "list.zip")
	writeZipWithEntry(t, zipPath, "book.fb2", fb2)

	st := newTestStore(t, dataDir)
	putTestBook(t, st, store.Book{
		UID:      1,
		Filename: "book.fb2",
		Path:     "Books/lib.inpx/list.inp/list.zip",
		Catalog:  "Books/lib.inpx/list.inp/list.zip",
		Ext:      "fb2",
		CatType:  store.CatInp,
		Avail:    2,
		Filesize: int64(len(fb2)),
	})
	c := NewCache(st, testConfig(dataDir, rootLib))
	ctx := context.Background()

	res, err := c.Thumbnail(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.NoCover {
		t.Fatal("expected cover")
	}
	if !bytes.Equal(res.Orig, cover) {
		t.Fatal("orig mismatch")
	}
	if res.OrigMime != "image/jpeg" {
		t.Fatalf("mime: %s", res.OrigMime)
	}
	stamp := strconv.Itoa(len(fb2))
	jpgPath, origPath := c.filePaths(1, stamp)
	if _, err := os.Stat(jpgPath); err != nil {
		t.Fatalf("jpg missing: %v", err)
	}
	if _, err := os.Stat(origPath); err != nil {
		t.Fatalf("orig missing: %v", err)
	}
	os.Remove(zipPath)
	res2, err := c.Thumbnail(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res2.NoCover {
		t.Fatal("cache hit failed after archive removal")
	}
	res3, err := c.FullCover(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(res3.Orig, cover) {
		t.Fatal("full cover mismatch")
	}
}

func TestCacheNegative(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")
	fb2 := makeFB2("", "", "")
	zipPath := filepath.Join(rootLib, "Books", "list.zip")
	writeZipWithEntry(t, zipPath, "book.fb2", fb2)

	st := newTestStore(t, dataDir)
	putTestBook(t, st, store.Book{
		UID: 2, Filename: "book.fb2",
		Path:    "Books/lib.inpx/list.inp/list.zip",
		CatType: store.CatInp, Avail: 2,
	})
	c := NewCache(st, testConfig(dataDir, rootLib))
	ctx := context.Background()

	res, err := c.Thumbnail(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoCover || !bytes.Equal(res.Thumb, NoCover()) {
		t.Fatal("expected nocover")
	}
	stamp := strconv.Itoa(len(fb2))
	m, has := c.getMark(2, stamp)
	if !has || m.State != "none" {
		t.Fatal("none marker missing")
	}
	os.Remove(zipPath)
	res2, err := c.Thumbnail(ctx, 2)
	if err != nil || !res2.NoCover {
		t.Fatal("negative marker not used")
	}
	if _, err := c.FullCover(ctx, 2); err != ErrNoCover {
		t.Fatalf("expected ErrNoCover, got %v", err)
	}
}

func TestCacheSourceMissing(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")

	st := newTestStore(t, dataDir)
	putTestBook(t, st, store.Book{
		UID: 3, Filename: "book.fb2",
		Path:    "Books/lib.inpx/list.inp/list.zip",
		CatType: store.CatInp, Avail: 2,
	})
	c := NewCache(st, testConfig(dataDir, rootLib))
	res, err := c.Thumbnail(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoCover {
		t.Fatal("expected nocover on missing source")
	}
	if _, has := c.getMark(3, "0"); has {
		t.Fatal("must not cache marker for missing source")
	}
}

func TestCacheLRU(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")

	st := newTestStore(t, dataDir)
	c := NewCache(st, testConfig(dataDir, rootLib))
	ctx := context.Background()

	stamps := map[uint64]string{}
	zipNames := map[uint64]string{}
	sizes := map[uint64]int64{}
	for i := uint64(1); i <= 3; i++ {
		cover := makeJPEG(t, int(300+i*10), 300)
		fb2 := makeFB2("img0", b64(cover), "")
		zipName := "list" + string(rune('0'+i)) + ".zip"
		zipNames[i] = zipName
		writeZipWithEntry(t, filepath.Join(rootLib, "Books", zipName), "book.fb2", fb2)
		putTestBook(t, st, store.Book{
			UID:      i,
			Filename: "book.fb2",
			Path:     "Books/lib.inpx/list.inp/" + zipName,
			CatType:  store.CatInp, Avail: 2,
		})
		if _, err := c.Thumbnail(ctx, i); err != nil {
			t.Fatal(err)
		}
		stamps[i] = strconv.Itoa(len(fb2))
		sizes[i] = int64(len(fb2))
	}

	marks := map[uint64]mark{}
	for i := uint64(1); i <= 3; i++ {
		m, has := c.getMark(i, stamps[i])
		if !has || m.State != "ok" {
			t.Fatalf("book %d: no ok mark", i)
		}
		m.Access = int64(100 * i)
		c.putMark(i, stamps[i], m)
		marks[i] = m
	}

	for i := uint64(1); i <= 3; i++ {
		os.Remove(filepath.Join(rootLib, "Books", zipNames[i]))
	}

	c.limit = marks[2].Jpg + marks[2].Orig + marks[3].Jpg + marks[3].Orig
	c.enforceLimit()

	jpg1, orig1 := c.filePaths(1, stamps[1])
	if _, err := os.Stat(jpg1); !os.IsNotExist(err) {
		t.Fatal("oldest jpg must be evicted")
	}
	if _, err := os.Stat(orig1); !os.IsNotExist(err) {
		t.Fatal("oldest orig must be evicted")
	}
	if _, has := c.getMark(1, stamps[1]); has {
		t.Fatal("evicted mark must be removed")
	}
	res2, err := c.Thumbnail(ctx, 2)
	if err != nil || res2.NoCover {
		t.Fatal("book 2 must survive from cache")
	}
	res3, err := c.Thumbnail(ctx, 3)
	if err != nil || res3.NoCover {
		t.Fatal("book 3 must survive from cache")
	}
}

func TestExtractMobiCover(t *testing.T) {
	data, err := os.ReadFile("../bookmeta/testdata/robin_cook.mobi")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Extract(data, "robin_cook.mobi")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 37293 {
		t.Fatalf("cover: %d bytes", len(got))
	}
}

func TestExtractMobiNoCover(t *testing.T) {
	data, err := os.ReadFile("../bookmeta/testdata/badfile.fb2")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Extract(data, "broken.mobi")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("expected nil cover for invalid mobi")
	}
}

func TestEnsureAnnotationsRetriesAfterSourceReadError(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")
	st := newTestStore(t, dataDir)

	book := store.Book{UID: 1, Path: "Books", Filename: "book.fb2", Ext: "fb2", Avail: 2}
	putTestBook(t, st, book)

	getStored := func(uid uint64) store.Book {
		t.Helper()
		var out store.Book
		err := st.View(func(tx *bolt.Tx) error {
			b, ok := store.GetBook(tx, uid)
			if !ok {
				t.Fatal("book missing")
			}
			out = b
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	got := []store.Book{book}
	EnsureAnnotations(st, rootLib, got)
	if got[0].Annotated || got[0].Annotation != "" {
		t.Fatalf("marked although source file is missing: %+v", got[0])
	}
	if stored := getStored(1); stored.Annotated {
		t.Fatalf("flag persisted although source file is missing: %+v", stored)
	}

	other := store.Book{UID: 2, Path: "Books", Filename: "cover.png", Ext: "png", Avail: 2}
	putTestBook(t, st, other)
	otherGot := []store.Book{other}
	EnsureAnnotations(st, rootLib, otherGot)
	if !otherGot[0].Annotated {
		t.Fatal("unextractable ext must stay marked")
	}

	src := filepath.Join(rootLib, "Books", "book.fb2")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	fb2 := []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.1">` +
		`<description><title-info><book-title>Test</book-title>` +
		`<annotation>Annotation text.</annotation>` +
		`</title-info></description><body/></FictionBook>`)
	if err := os.WriteFile(src, fb2, 0o644); err != nil {
		t.Fatal(err)
	}

	retry := []store.Book{getStored(1)}
	EnsureAnnotations(st, rootLib, retry)
	if retry[0].Annotation != "Annotation text." {
		t.Fatalf("annotation not extracted on retry: %q", retry[0].Annotation)
	}
	if stored := getStored(1); stored.Annotation != "Annotation text." || !stored.Annotated {
		t.Fatalf("annotation not persisted on retry: %+v", stored)
	}
}

func TestCoverUnavailableBookNotServed(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	rootLib := filepath.Join(tmp, "lib")
	cover := makeJPEG(t, 500, 400)
	fb2 := makeFB2("img0", b64(cover), "")
	zipPath := filepath.Join(rootLib, "Books", "list.zip")
	writeZipWithEntry(t, zipPath, "book.fb2", fb2)

	st := newTestStore(t, dataDir)
	putTestBook(t, st, store.Book{
		UID:      1,
		Filename: "book.fb2",
		Path:     "Books/list.zip",
		Catalog:  "Books/list.zip",
		Ext:      "fb2",
		CatType:  store.CatZip,
		Avail:    2,
		Filesize: int64(len(fb2)),
	})
	c := NewCache(st, testConfig(dataDir, rootLib))
	ctx := context.Background()

	res, err := c.Thumbnail(ctx, 1)
	if err != nil || res.NoCover {
		t.Fatalf("cover expected: %v %+v", err, res)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		b, ok := store.GetBook(tx, 1)
		if !ok {
			t.Fatal("book missing")
		}
		b.Avail = 0
		return store.PutBook(tx, b)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Thumbnail(ctx, 1); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("thumb of unavailable book: %v", err)
	}
	if _, err := c.FullCover(ctx, 1); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("full cover of unavailable book: %v", err)
	}
}
