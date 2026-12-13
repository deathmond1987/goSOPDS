package scan

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/text/encoding/charmap"

	"gosopds/internal/bookmeta"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

func decodeZipName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	if r, err := charmap.CodePage866.NewDecoder().String(name); err == nil {
		return r
	}
	return name
}

func countCatalogBooks(tx *bolt.Tx, catalog string) int {
	prefix := []byte(catalog + "\x00")
	n := 0
	c := tx.Bucket([]byte("cat_books")).Cursor()
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		n++
	}
	return n
}

func (s *Scanner) collectDir(ctx context.Context, dir, root string, files []os.DirEntry, tasks chan<- task, batches chan<- batch, stats *Stats) error {
	relDir, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	relDir = filepath.ToSlash(relDir)
	dispatched := false
	for _, e := range files {
		name := e.Name()
		ext := strings.ToLower(path.Ext(name))
		abs := filepath.Join(dir, name)
		if ext == ".zip" {
			if !s.cfg.ZipScan {
				stats.IgnoredFiles.Add(1)
				continue
			}
			if err := s.collectZip(ctx, abs, relDir, name, tasks, batches, stats); err != nil {
				return err
			}
			continue
		}
		if !s.bookExts[ext] {
			stats.IgnoredFiles.Add(1)
			continue
		}
		fi, err := os.Stat(abs)
		if err != nil {
			stats.FilesDone.Add(1)
			continue
		}
		identity := relDir + "/" + name
		known := false
		if err := s.st.View(func(tx *bolt.Tx) error {
			_, ok := s.st.LookupUID(tx, identity)
			known = ok
			return nil
		}); err != nil {
			return err
		}
		if known {
			sendBatch(ctx, batches, batch{Kind: kindMarkBook, Marks: []string{identity}})
			stats.FilesDone.Add(1)
			continue
		}
		if !dispatched {
			if err := s.st.Update(func(tx *bolt.Tx) error {
				return store.EnsureCatalogPath(tx, relDir, store.CatNormal, 0, false)
			}); err != nil {
				return err
			}
			dispatched = true
		}
		select {
		case tasks <- task{Kind: taskFile, Abs: abs, Name: name, RelDir: relDir, Size: fi.Size()}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *Scanner) collectZip(ctx context.Context, abs, relDir, name string, tasks chan<- task, batches chan<- batch, stats *Stats) error {
	relFile := name
	if relDir != "." {
		relFile = relDir + "/" + name
	}
	fi, err := os.Stat(abs)
	if err != nil {
		stats.FilesDone.Add(1)
		return nil
	}
	zsize := fi.Size()
	skip := false
	if err := s.st.View(func(tx *bolt.Tx) error {
		node, ok := store.GetCatalogNode(tx, relFile)
		if !ok || node.CatType != store.CatZip || node.Size != zsize {
			return nil
		}
		if countCatalogBooks(tx, relFile) > 0 {
			skip = true
		}
		return nil
	}); err != nil {
		return err
	}
	if skip {
		sendBatch(ctx, batches, batch{Kind: kindMarkCatalog, Marks: []string{relFile}})
		stats.ArchivesSkipped.Add(1)
		stats.FilesDone.Add(1)
		return nil
	}
	f, err := os.Open(abs)
	if err != nil {
		stats.BadArchives.Add(1)
		stats.FilesDone.Add(1)
		return nil
	}
	defer f.Close()
	zr, err := zip.NewReader(f, zsize)
	if err != nil {
		stats.BadArchives.Add(1)
		stats.FilesDone.Add(1)
		return nil
	}
	if err := s.st.Update(func(tx *bolt.Tx) error {
		return store.EnsureCatalogPath(tx, relFile, store.CatZip, zsize, true)
	}); err != nil {
		return err
	}
	var entries []zipEntryRec
	var marks []string
	for i, zf := range zr.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		decName := decodeZipName(zf.Name)
		if !s.bookExts[strings.ToLower(path.Ext(decName))] {
			continue
		}
		identity := relFile + "/" + decName
		known := false
		if err := s.st.View(func(tx *bolt.Tx) error {
			_, ok := s.st.LookupUID(tx, identity)
			known = ok
			return nil
		}); err != nil {
			return err
		}
		if known {
			marks = append(marks, identity)
			continue
		}
		entries = append(entries, zipEntryRec{Idx: i, Name: decName, Size: zf.FileInfo().Size()})
	}
	if len(marks) > 0 {
		sendBatch(ctx, batches, batch{Kind: kindMarkBook, Marks: marks})
	}
	if len(entries) == 0 {
		stats.ArchivesScanned.Add(1)
		stats.FilesDone.Add(1)
		return nil
	}
	select {
	case tasks <- task{Kind: taskZip, Abs: abs, RelFile: relFile, Size: zsize, ZipEntry: entries}:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (s *Scanner) processFile(t task, stats *Stats) *fallbackBook {
	data, err := os.ReadFile(t.Abs)
	if err != nil {
		s.log.Warn("read book file", "file", t.Abs, "err", err)
		stats.BadFiles.Add(1)
		return nil
	}
	meta, err := bookmeta.Parse(data, t.Name)
	if err != nil {
		s.log.Warn("parse book", "file", t.Abs, "err", err)
		stats.BadFiles.Add(1)
		return nil
	}
	fb := s.normalizeBook(meta, t.Size)
	return &fb
}

func (s *Scanner) processZip(t task, stats *Stats) []fallbackBook {
	f, err := os.Open(t.Abs)
	if err != nil {
		s.log.Warn("open archive", "file", t.Abs, "err", err)
		stats.BadArchives.Add(1)
		return nil
	}
	defer f.Close()
	zr, err := zip.NewReader(f, t.Size)
	if err != nil {
		s.log.Warn("read archive", "file", t.Abs, "err", err)
		stats.BadArchives.Add(1)
		return nil
	}
	var books []fallbackBook
	badEntries := false
	for _, ze := range t.ZipEntry {
		if ze.Idx >= len(zr.File) {
			badEntries = true
			continue
		}
		rc, err := zr.File[ze.Idx].Open()
		if err != nil {
			badEntries = true
			continue
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			badEntries = true
			continue
		}
		meta, err := bookmeta.Parse(data, ze.Name)
		if err != nil {
			s.log.Warn("parse book", "archive", t.Abs, "entry", ze.Name, "err", err)
			stats.BadFiles.Add(1)
			continue
		}
		books = append(books, s.normalizeBook(meta, ze.Size))
	}
	if badEntries {
		stats.BadArchives.Add(1)
	}
	stats.ArchivesScanned.Add(1)
	return books
}

func (s *Scanner) normalizeBook(meta *bookmeta.Meta, size int64) fallbackBook {
	n := bookmeta.Normalize(meta, s.langs)
	return fallbackBook{
		Filename:    meta.Name,
		Title:       n.Title,
		Annotation:  n.Annotation,
		DocDate:     n.DocDate,
		Lang:        n.Lang,
		LangCode:    langCode(n.Title),
		Authors:     n.Authors,
		Genres:      n.Genres,
		SeriesTitle: n.SeriesTitle,
		SeriesIndex: n.SeriesIndex,
		HasSeries:   n.HasSeries,
		Size:        size,
		Ext:         meta.Format,
	}
}

func (s *Scanner) applyFallbackBooks(tx *bolt.Tx, b batch, scanID int64, stats *Stats) error {
	if err := store.EnsureCatalogPath(tx, b.Catalog, b.CatType, b.CatalogSize, b.CatType == store.CatZip); err != nil {
		return err
	}
	for i := range b.Books {
		if err := s.applyFallbackBook(tx, b.Catalog, b.CatType, b.Books[i], scanID, stats); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) applyFallbackBook(tx *bolt.Tx, catalog string, catType int, fb fallbackBook, scanID int64, stats *Stats) error {
	identity := catalog + "/" + fb.Filename
	if uid, ok := s.st.LookupUID(tx, identity); ok {
		if book, found := store.GetBook(tx, uid); found {
			book.Seen = scanID
			availChanged := book.Avail != 2
			if availChanged {
				book.Avail = 2
			}
			if err := store.PutBook(tx, book); err != nil {
				return err
			}
			if availChanged {
				if err := search.UpdateBookIndex(tx, book); err != nil {
					return err
				}
			}
			stats.BooksUnchanged.Add(1)
			return nil
		}
		if err := s.st.DeleteUID(tx, identity); err != nil {
			return err
		}
		stats.StaleHealed.Add(1)
	}
	uid, err := s.st.NextUID(tx)
	if err != nil {
		return err
	}
	book := store.Book{
		UID:          uid,
		Filename:     fb.Filename,
		Path:         catalog,
		Catalog:      catalog,
		Ext:          fb.Ext,
		Title:        fb.Title,
		Annotation:   fb.Annotation,
		Annotated:    fb.Annotation != "",
		Docdate:      fb.DocDate,
		Lang:         fb.Lang,
		LangCode:     fb.LangCode,
		Filesize:     fb.Size,
		CatType:      catType,
		Avail:        2,
		Seen:         scanID,
		Registerdate: store.NowRFC3339(),
		Authors:      fb.Authors,
		Genres:       fb.Genres,
	}
	if fb.HasSeries && fb.SeriesTitle != "" {
		book.Series = []store.SeriesRef{{Ser: fb.SeriesTitle, No: fb.SeriesIndex}}
	}
	if err := store.PutBook(tx, book); err != nil {
		return err
	}
	if err := s.st.PutUID(tx, identity, uid); err != nil {
		return err
	}
	uidKeyStr := string(store.UIDKey(uid))
	if err := tx.Bucket([]byte("cat_books")).Put([]byte(catalog+"\x00"+uidKeyStr), []byte{}); err != nil {
		return err
	}
	ab := tx.Bucket([]byte("authors"))
	for _, a := range fb.Authors {
		if ab.Get([]byte(a)) == nil {
			if err := ab.Put([]byte(a), toJSON(store.AuthorRec{Name: a, LangCode: langCode(a)})); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("author_books")).Put([]byte(a+"\x00"+uidKeyStr), []byte{}); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "A:"+a); err != nil {
			return err
		}
	}
	gb := tx.Bucket([]byte("genres"))
	for _, g := range fb.Genres {
		if gb.Get([]byte(g)) == nil {
			if err := gb.Put([]byte(g), toJSON(store.GenreRec{Genre: g, Section: unknownGenre, Subsection: g})); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("genre_books")).Put([]byte(g+"\x00"+uidKeyStr), []byte{}); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "G:"+g); err != nil {
			return err
		}
	}
	sb := tx.Bucket([]byte("series"))
	if fb.HasSeries && fb.SeriesTitle != "" {
		sn := fb.SeriesTitle
		if sb.Get([]byte(sn)) == nil {
			if err := sb.Put([]byte(sn), toJSON(store.SeriesRec{Ser: sn, LangCode: langCode(sn)})); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("series_books")).Put([]byte(sn+"\x00"+uidKeyStr), []byte(strconv.Itoa(fb.SeriesIndex))); err != nil {
			return err
		}
		if err := store.IncLookup(tx, "S:"+sn); err != nil {
			return err
		}
	}
	if err := search.IndexBook(tx, uid, fb.Title, book.Docdate, book.Avail); err != nil {
		return err
	}
	stats.BooksAdded.Add(1)
	return nil
}
