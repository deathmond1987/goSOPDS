package covers

import (
	"archive/zip"
	"os"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/bookmeta"
	"gosopds/internal/store"
)

func ReadSource(b store.Book, root string) ([]byte, error) {
	plainPath, archivePath, entryName := ResolveSource(b, root)
	if plainPath != "" {
		return os.ReadFile(plainPath)
	}
	data, _, err := readZipEntryFile(archivePath, entryName)
	return data, err
}

func SourceSize(b store.Book, root string) (int64, error) {
	plainPath, archivePath, entryName := ResolveSource(b, root)
	if plainPath != "" {
		fi, err := os.Stat(plainPath)
		if err != nil {
			return 0, err
		}
		return fi.Size(), nil
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return 0, err
	}
	for _, zf := range zr.File {
		if zf.Name == entryName {
			return int64(zf.UncompressedSize64), nil
		}
	}
	return 0, os.ErrNotExist
}

func EnsureAnnotations(st *store.Store, root string, books []store.Book) {
	var dirty []store.Book
	for i := range books {
		b := &books[i]
		if b.Annotated || b.Avail == 0 {
			continue
		}
		if bookmeta.AnnotationExt(b.Ext) {
			data, err := ReadSource(*b, root)
			if err != nil {
				continue
			}
			if text := bookmeta.AnnotationFromBook(*b, data); text != "" {
				b.Annotation = text
			}
		}
		b.Annotated = true
		dirty = append(dirty, *b)
	}
	if len(dirty) == 0 {
		return
	}
	_ = st.Update(func(tx *bolt.Tx) error {
		for _, b := range dirty {
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
}
