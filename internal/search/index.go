package search

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const titleRunes = 512

var chunkUIDs = 8192

var facetChars = "f:"

var langCyrillic = "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЬЫЪЭЮЯабвгдеёжзийклмнопрстуфхцчшщьыъэюя"
var langLatin = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
var langDigits = "0123456789"

func SearchTitle(title string) string {
	r := []rune(title)
	if len(r) > titleRunes {
		r = r[:titleRunes]
	}
	return strings.ToUpper(string(r))
}

func langCodeOf(s string) int {
	if s == "" {
		return 9
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case strings.ContainsRune(langCyrillic, r):
		return 1
	case strings.ContainsRune(langLatin, r):
		return 2
	case strings.ContainsRune(langDigits, r):
		return 3
	}
	return 9
}

func Trigrams(s string) []string {
	r := []rune(s)
	if len(r) < 3 {
		return nil
	}
	seen := make(map[string]struct{}, len(r))
	out := make([]string, 0, len(r))
	for i := 0; i+3 <= len(r); i++ {
		t := string(r[i : i+3])
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func chunkKey(prefix string, idx int) string {
	return prefix + fmt.Sprintf("%06d", idx)
}

func appendUID(tx *bolt.Tx, bucket string, prefix string, uid uint64) error {
	b := tx.Bucket([]byte(bucket))
	raw := b.Get([]byte(prefix))
	n := 0
	if len(raw) == 8 {
		n = int(binary.BigEndian.Uint64(raw))
	}
	idx := n / chunkUIDs
	off := n % chunkUIDs
	ckey := []byte(chunkKey(prefix, idx))
	cur := b.Get(ckey)
	if cur == nil {
		if off != 0 {
			return fmt.Errorf("search: missing chunk %s for %s", ckey, prefix)
		}
		blob := make([]byte, 8)
		binary.BigEndian.PutUint64(blob, uid)
		if err := b.Put(ckey, blob); err != nil {
			return err
		}
	} else {
		list := decodeUIDs(cur)
		if off < len(list) {
			if list[off] == uid {
				return nil
			}
			list[off] = uid
		} else if off == len(list) {
			list = append(list, uid)
		} else {
			return fmt.Errorf("search: chunk %s gap at %d (len %d)", ckey, off, len(list))
		}
		if err := b.Put(ckey, encodeUIDs(list)); err != nil {
			return err
		}
	}
	var cnt [8]byte
	binary.BigEndian.PutUint64(cnt[:], uint64(n+1))
	return b.Put([]byte(prefix), cnt[:])
}

func encodeUIDs(list []uint64) []byte {
	blob := make([]byte, 8*len(list))
	for i, uid := range list {
		binary.BigEndian.PutUint64(blob[i*8:], uid)
	}
	return blob
}

func decodeUIDs(raw []byte) []uint64 {
	if len(raw)%8 != 0 {
		return nil
	}
	out := make([]uint64, 0, len(raw)/8)
	for i := 0; i+8 <= len(raw); i += 8 {
		out = append(out, binary.BigEndian.Uint64(raw[i:]))
	}
	return out
}

func ttlKey(st string, uid uint64) []byte {
	return []byte(st + "\x00" + string(store.UIDKey(uid)))
}

func tuidValue(st, docdate string, avail int) []byte {
	return []byte(st + "\x00" + docdate + "\x00" + strconv.Itoa(avail))
}

func ttlValue(docdate string, avail int) []byte {
	return []byte(docdate + "\x00" + strconv.Itoa(avail))
}

func dkeyTitle(title string) string {
	return strings.ToUpper(strings.TrimSpace(title))
}

func dkeyKey(title string, uid uint64) []byte {
	return []byte(dkeyTitle(title) + "\x00" + string(store.UIDKey(uid)))
}

func dkeyPrefix(title string) []byte {
	return []byte(dkeyTitle(title) + "\x00")
}

func putTitleEntries(tx *bolt.Tx, st, title, docdate string, avail int, uid uint64) error {
	if err := tx.Bucket([]byte("tuid")).Put(store.UIDKey(uid), tuidValue(st, docdate, avail)); err != nil {
		return err
	}
	if err := tx.Bucket([]byte("dkey")).Put(dkeyKey(title, uid), ttlValue(docdate, avail)); err != nil {
		return err
	}
	return tx.Bucket([]byte("ttl")).Put(ttlKey(st, uid), ttlValue(docdate, avail))
}

func indexTokens(tx *bolt.Tx, st string, uid uint64) error {
	for _, tri := range Trigrams(st) {
		if err := appendUID(tx, "tok", tri+"\x00", uid); err != nil {
			return err
		}
	}
	return nil
}

func unindexTokens(tx *bolt.Tx, st string, uid uint64) error {
	for _, tri := range Trigrams(st) {
		if err := deleteUID(tx, "tok", tri+"\x00", uid); err != nil {
			return err
		}
	}
	return nil
}

func charsPrefixes(st string) []string {
	lc := langCodeOf(st)
	r := []rune(st)
	out := make([]string, 0, 3)
	for l := 1; l <= 3 && l <= len(r); l++ {
		out = append(out, facetKey(lc, l, string(r[:l]))+"\x00")
	}
	return out
}

func indexChars(tx *bolt.Tx, st string, uid uint64) error {
	for _, key := range charsPrefixes(st) {
		if err := appendUID(tx, "chars", key, uid); err != nil {
			return err
		}
	}
	return nil
}

func unindexChars(tx *bolt.Tx, st string, uid uint64) error {
	for _, key := range charsPrefixes(st) {
		if err := deleteUID(tx, "chars", key, uid); err != nil {
			return err
		}
	}
	return nil
}

func readTUID(tx *bolt.Tx, uid uint64) (string, int, bool) {
	raw := tx.Bucket([]byte("tuid")).Get(store.UIDKey(uid))
	if raw == nil {
		return "", 0, false
	}
	st, _, avail, ok := parseTuidValue(raw)
	if !ok {
		return "", 0, false
	}
	return st, avail, true
}

func IndexBook(tx *bolt.Tx, uid uint64, title, docdate string, avail int) error {
	st := SearchTitle(title)
	if avail != 0 {
		if err := indexTokens(tx, st, uid); err != nil {
			return err
		}
		if err := indexChars(tx, st, uid); err != nil {
			return err
		}
	}
	return putTitleEntries(tx, st, title, docdate, avail, uid)
}

func UpdateBookIndex(tx *bolt.Tx, b store.Book) error {
	st := SearchTitle(b.Title)
	prevSt, prevAvail, known := readTUID(tx, b.UID)
	if err := putTitleEntries(tx, st, b.Title, b.Docdate, b.Avail, b.UID); err != nil {
		return err
	}
	if !known {
		return nil
	}
	switch {
	case prevSt != st:
		if err := unindexTokens(tx, prevSt, b.UID); err != nil {
			return err
		}
		if err := unindexChars(tx, prevSt, b.UID); err != nil {
			return err
		}
		if b.Avail == 0 {
			return nil
		}
		if err := indexTokens(tx, st, b.UID); err != nil {
			return err
		}
		return indexChars(tx, st, b.UID)
	case prevAvail == 0:
		if b.Avail == 0 {
			return nil
		}
		return indexChars(tx, st, b.UID)
	case b.Avail == 0:
		return unindexChars(tx, prevSt, b.UID)
	}
	return nil
}

func UnindexBook(tx *bolt.Tx, uid uint64, title string) error {
	st := SearchTitle(title)
	if err := unindexTokens(tx, st, uid); err != nil {
		return err
	}
	if err := unindexChars(tx, st, uid); err != nil {
		return err
	}
	if err := tx.Bucket([]byte("dkey")).Delete(dkeyKey(title, uid)); err != nil {
		return err
	}
	return tx.Bucket([]byte("ttl")).Delete(ttlKey(st, uid))
}

func indexReady(tx *bolt.Tx) bool {
	b := tx.Bucket([]byte("meta"))
	if b == nil {
		return false
	}
	return string(b.Get([]byte("idx_state"))) == "done"
}

func dkeyReady(tx *bolt.Tx) bool {
	b := tx.Bucket([]byte("meta"))
	if b == nil {
		return false
	}
	return string(b.Get([]byte("dkey_state"))) == "done"
}

func deleteUID(tx *bolt.Tx, bucket, prefix string, uid uint64) error {
	b := tx.Bucket([]byte(bucket))
	raw := b.Get([]byte(prefix))
	if len(raw) != 8 {
		return nil
	}
	n := int(binary.BigEndian.Uint64(raw))
	for idx := 0; idx*chunkUIDs < n; idx++ {
		ckey := []byte(chunkKey(prefix, idx))
		cur := b.Get(ckey)
		if cur == nil {
			continue
		}
		list := decodeUIDs(cur)
		for i, v := range list {
			if v != uid {
				continue
			}
			list[i] = 0
			return b.Put(ckey, encodeUIDs(list))
		}
	}
	return nil
}

func Reindex(tx *bolt.Tx) (ReindexStats, error) {
	var st ReindexStats
	for _, name := range []string{"tok", "chars", "ttl", "tuid", "dkey"} {
		if err := tx.DeleteBucket([]byte(name)); err != nil {
			return st, err
		}
		if _, err := tx.CreateBucket([]byte(name)); err != nil {
			return st, err
		}
	}
	c := tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b struct {
			UID     uint64 `json:"uid"`
			Title   string `json:"title"`
			Docdate string `json:"docdate"`
			Avail   int    `json:"avail"`
		}
		if err := json.Unmarshal(v, &b); err != nil {
			return st, err
		}
		if err := IndexBook(tx, b.UID, b.Title, b.Docdate, b.Avail); err != nil {
			return st, err
		}
		if b.Avail != 0 {
			st.Books++
		}
	}
	st.Tokens = countMetaKeys(tx.Bucket([]byte("tok")))
	st.Facets = countMetaKeys(tx.Bucket([]byte("chars")))
	backfilled, err := store.BackfillBookRefs(tx)
	if err != nil {
		return st, err
	}
	st.Backfilled = backfilled
	meta := tx.Bucket([]byte("meta"))
	meta.Delete([]byte("idx_progress"))
	if err := meta.Put([]byte("dkey_state"), []byte("done")); err != nil {
		return st, err
	}
	if err := meta.Put([]byte("idx_state"), []byte("done")); err != nil {
		return st, err
	}
	return st, nil
}

type ReindexStats struct {
	Books      int
	Tokens     int
	Facets     int
	Backfilled int
}

func countMetaKeys(b *bolt.Bucket) int {
	n := 0
	c := b.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if len(v) == 8 && bytes.HasSuffix(k, []byte("\x00")) {
			n++
		}
	}
	return n
}
