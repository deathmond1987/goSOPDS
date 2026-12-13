package covers

import (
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
