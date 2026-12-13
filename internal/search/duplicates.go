package search

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/dedupe"
	"gosopds/internal/store"
)

// Duplicates returns available books that share the dedupe key of base
// (same normalized title and author set), sorted by docdate descending.
// When the dkey index is complete it scans only matching titles; otherwise
// it falls back to a full scan of the books bucket.
func Duplicates(tx *bolt.Tx, base store.Book) ([]store.Book, error) {
	key := dedupe.Key(base)
	var out []store.Book
	if db := tx.Bucket([]byte("dkey")); db != nil && indexReady(tx) && dkeyReady(tx) {
		prefix := dkeyPrefix(base.Title)
		c := db.Cursor()
		for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			uid, err := strconv.ParseUint(string(k[len(prefix):]), 10, 64)
			if err != nil || uid == base.UID {
				continue
			}
			b, ok := store.GetBook(tx, uid)
			if !ok || b.Avail == 0 || dedupe.Key(b) != key {
				continue
			}
			out = append(out, b)
		}
	} else {
		c := tx.Bucket([]byte("books")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var b store.Book
			if json.Unmarshal(v, &b) != nil || b.UID == base.UID || b.Avail == 0 {
				continue
			}
			if dedupe.Key(b) == key {
				out = append(out, b)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Docdate != out[j].Docdate {
			return out[i].Docdate > out[j].Docdate
		}
		return out[i].UID < out[j].UID
	})
	return out, nil
}
