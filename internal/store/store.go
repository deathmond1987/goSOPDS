package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const SchemaVersion = 2

const NameIndexVersion = 1

const nameIndexKey = "name_index"

var nameIndexes = [][2]string{
	{"authors", "authors_upper"},
	{"series", "series_upper"},
}

var Buckets = [][]byte{
	[]byte("meta"),
	[]byte("catalog"),
	[]byte("books"),
	[]byte("uidmap"),
	[]byte("cat_books"),
	[]byte("author_books"),
	[]byte("genre_books"),
	[]byte("series_books"),
	[]byte("authors"),
	[]byte("authors_upper"),
	[]byte("genres"),
	[]byte("series"),
	[]byte("series_upper"),
	[]byte("lookup"),
	[]byte("counter"),
	[]byte("settings"),
	[]byte("inp_stamps"),
	[]byte("tok"),
	[]byte("chars"),
	[]byte("ttl"),
	[]byte("tuid"),
	[]byte("dkey"),
	[]byte("covers"),
	[]byte("users"),
	[]byte("shelves"),
	[]byte("progress"),
	[]byte("sessions"),
	[]byte("torrent"),
	[]byte("tgchats"),
	[]byte("tgstate"),
}

const (
	CatNormal = 0
	CatZip    = 1
	CatInpx   = 2
	CatInp    = 3
)

type Store struct {
	db   *bolt.DB
	path string
}

type CatalogNode struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Parent  string `json:"parent"`
	CatType int    `json:"cat_type"`
	Size    int64  `json:"size"`
}

type Book struct {
	UID          uint64      `json:"uid"`
	Filename     string      `json:"filename"`
	Path         string      `json:"path"`
	Catalog      string      `json:"catalog"`
	Ext          string      `json:"ext"`
	Title        string      `json:"title"`
	Annotation   string      `json:"annotation"`
	Annotated    bool        `json:"annotated"`
	Docdate      string      `json:"docdate"`
	Lang         string      `json:"lang"`
	LangCode     int         `json:"lang_code"`
	Filesize     int64       `json:"filesize"`
	CatType      int         `json:"cat_type"`
	Avail        int         `json:"avail"`
	Seen         int64       `json:"seen"`
	Registerdate string      `json:"registerdate"`
	Authors      []string    `json:"authors,omitempty"`
	Genres       []string    `json:"genres,omitempty"`
	Series       []SeriesRef `json:"series,omitempty"`
}

type SeriesRef struct {
	Ser string `json:"ser"`
	No  int    `json:"no"`
}

type AuthorRec struct {
	Name     string `json:"name"`
	LangCode int    `json:"lang_code"`
}

type GenreRec struct {
	Genre      string `json:"genre"`
	Section    string `json:"section"`
	Subsection string `json:"subsection"`
}

type SeriesRec struct {
	Ser      string `json:"ser"`
	LangCode int    `json:"lang_code"`
}

type Stamp struct {
	Size  int64 `json:"size"`
	Mtime int64 `json:"mtime"`
}

type Setting struct {
	Value      string `json:"value"`
	UpdateTime string `json:"update_time"`
}

type Counter struct {
	Value      int64  `json:"value"`
	UpdateTime string `json:"update_time"`
}

func Open(path string) (*Store, error) { return OpenWithTimeout(path, 30*time.Second) }

func OpenWithTimeout(path string, timeout time.Duration) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o644, &bolt.Options{Timeout: timeout, NoSync: true})
	if err != nil {
		return nil, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range Buckets {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		meta := tx.Bucket([]byte("meta"))
		ver := meta.Get([]byte("schema_version"))
		switch {
		case ver == nil:
			if err := meta.Put([]byte("schema_version"), []byte(strconv.Itoa(SchemaVersion))); err != nil {
				return err
			}
		default:
			stored, verr := strconv.Atoi(string(ver))
			if verr != nil || stored > SchemaVersion {
				return fmt.Errorf("schema version mismatch: file=%s code=%d", ver, SchemaVersion)
			}
			if stored < SchemaVersion {
				if err := meta.Put([]byte("schema_version"), []byte(strconv.Itoa(SchemaVersion))); err != nil {
					return err
				}
			}
		}
		if !nameIndexUpToDate(tx) {
			return RebuildNameIndex(tx)
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Path() string { return s.path }

func (s *Store) View(fn func(tx *bolt.Tx) error) error { return s.db.View(fn) }

func (s *Store) Update(fn func(tx *bolt.Tx) error) error { return s.db.Update(fn) }

func (s *Store) Ping() error {
	return s.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("meta")) == nil {
			return fmt.Errorf("meta bucket missing")
		}
		return nil
	})
}

func UIDKey(uid uint64) []byte {
	return []byte(fmt.Sprintf("%020d", uid))
}

func (s *Store) NextUID(tx *bolt.Tx) (uint64, error) {
	meta := tx.Bucket([]byte("meta"))
	cur := meta.Get([]byte("next_uid"))
	uid := uint64(1)
	if len(cur) > 0 {
		var err error
		uid, err = strconv.ParseUint(string(cur), 10, 64)
		if err != nil {
			return 0, err
		}
	}
	if err := meta.Put([]byte("next_uid"), []byte(strconv.FormatUint(uid+1, 10))); err != nil {
		return 0, err
	}
	return uid, nil
}

func (s *Store) LookupUID(tx *bolt.Tx, identity string) (uint64, bool) {
	v := tx.Bucket([]byte("uidmap")).Get([]byte(identity))
	if len(v) != 8 {
		return 0, false
	}
	return binary.BigEndian.Uint64(v), true
}

func (s *Store) PutUID(tx *bolt.Tx, identity string, uid uint64) error {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uid)
	return tx.Bucket([]byte("uidmap")).Put([]byte(identity), buf[:])
}

func (s *Store) DeleteUID(tx *bolt.Tx, identity string) error {
	return tx.Bucket([]byte("uidmap")).Delete([]byte(identity))
}

func EnsureCatalogPath(tx *bolt.Tx, path string, catType int, size int64, update bool) error {
	path = filepath.Clean(path)
	if path == "" || path == "." || path == "/" {
		return putCatalog(tx, CatalogNode{Path: ".", Name: ".", CatType: CatNormal}, false)
	}
	head, tail := splitLast(path)
	if head == "" {
		if err := EnsureCatalogPath(tx, ".", CatNormal, 0, false); err != nil {
			return err
		}
		head = "."
	} else {
		if err := EnsureCatalogPath(tx, head, CatNormal, 0, false); err != nil {
			return err
		}
	}
	return putCatalog(tx, CatalogNode{Path: path, Name: tail, Parent: head, CatType: catType, Size: size}, update)
}

func putCatalog(tx *bolt.Tx, n CatalogNode, update bool) error {
	return UpsertCatalogNode(tx, n, update)
}

func UpsertCatalogNode(tx *bolt.Tx, n CatalogNode, update bool) error {
	b := tx.Bucket([]byte("catalog"))
	raw := b.Get([]byte(n.Path))
	if raw == nil {
		return b.Put([]byte(n.Path), mustJSON(n))
	}
	if !update {
		return nil
	}
	var existing CatalogNode
	if err := json.Unmarshal(raw, &existing); err != nil {
		return err
	}
	if existing.Size == n.Size && existing.CatType == n.CatType && existing.Name == n.Name && existing.Parent == n.Parent {
		return nil
	}
	existing.Size = n.Size
	existing.CatType = n.CatType
	existing.Name = n.Name
	existing.Parent = n.Parent
	return b.Put([]byte(existing.Path), mustJSON(existing))
}

func splitLast(p string) (string, string) {
	i := len(p) - 1
	for i > 0 && p[i] != '/' {
		i--
	}
	if i == 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func GetBook(tx *bolt.Tx, uid uint64) (Book, bool) {
	raw := tx.Bucket([]byte("books")).Get(UIDKey(uid))
	if raw == nil {
		return Book{}, false
	}
	var b Book
	if err := json.Unmarshal(raw, &b); err != nil {
		return Book{}, false
	}
	return b, true
}

func PutBook(tx *bolt.Tx, b Book) error {
	return tx.Bucket([]byte("books")).Put(UIDKey(b.UID), mustJSON(b))
}

func GetCatalogNode(tx *bolt.Tx, path string) (CatalogNode, bool) {
	raw := tx.Bucket([]byte("catalog")).Get([]byte(path))
	if raw == nil {
		return CatalogNode{}, false
	}
	var n CatalogNode
	if err := json.Unmarshal(raw, &n); err != nil {
		return CatalogNode{}, false
	}
	return n, true
}

func GetStamp(tx *bolt.Tx, key string) (Stamp, bool) {
	raw := tx.Bucket([]byte("inp_stamps")).Get([]byte(key))
	if raw == nil {
		return Stamp{}, false
	}
	var st Stamp
	if err := json.Unmarshal(raw, &st); err != nil {
		return Stamp{}, false
	}
	return st, true
}

func PutStamp(tx *bolt.Tx, key string, st Stamp) error {
	return tx.Bucket([]byte("inp_stamps")).Put([]byte(key), mustJSON(st))
}

func IncLookup(tx *bolt.Tx, key string) error {
	b := tx.Bucket([]byte("lookup"))
	raw := b.Get([]byte(key))
	n := int64(0)
	if raw != nil {
		if err := json.Unmarshal(raw, &n); err != nil {
			return err
		}
	}
	n++
	return b.Put([]byte(key), mustJSON(n))
}

func GetCounter(tx *bolt.Tx, name string) (Counter, bool) {
	raw := tx.Bucket([]byte("counter")).Get([]byte(name))
	if raw == nil {
		return Counter{}, false
	}
	var c Counter
	if err := json.Unmarshal(raw, &c); err != nil {
		return Counter{}, false
	}
	return c, true
}

func PutCounter(tx *bolt.Tx, name string, value int64) error {
	return tx.Bucket([]byte("counter")).Put([]byte(name), mustJSON(Counter{
		Value: value, UpdateTime: time.Now().UTC().Format(time.RFC3339),
	}))
}

func Count(tx *bolt.Tx, bucket string) int {
	return tx.Bucket([]byte(bucket)).Stats().KeyN
}

// NameUpper returns the upper-case facet key of a name, truncated to 128 runes.
func NameUpper(s string) string {
	rs := []rune(strings.ToUpper(s))
	if len(rs) > 128 {
		rs = rs[:128]
	}
	return string(rs)
}

func nameIndexEntryKey(name string) []byte {
	return []byte(NameUpper(name) + "\x00" + name)
}

// PutNameIndexEntry adds one name to an upper-case name index bucket.
func PutNameIndexEntry(tx *bolt.Tx, upperBucket, name string) error {
	b, err := tx.CreateBucketIfNotExists([]byte(upperBucket))
	if err != nil {
		return err
	}
	return b.Put(nameIndexEntryKey(name), []byte{})
}

// PutAuthor stores an author record when absent and keeps the name index in sync.
func PutAuthor(tx *bolt.Tx, name string, rec AuthorRec) error {
	if err := PutNameIndexEntry(tx, "authors_upper", name); err != nil {
		return err
	}
	b := tx.Bucket([]byte("authors"))
	if b.Get([]byte(name)) != nil {
		return nil
	}
	return b.Put([]byte(name), mustJSON(rec))
}

// PutSeries stores a series record when absent and keeps the name index in sync.
func PutSeries(tx *bolt.Tx, name string, rec SeriesRec) error {
	if err := PutNameIndexEntry(tx, "series_upper", name); err != nil {
		return err
	}
	b := tx.Bucket([]byte("series"))
	if b.Get([]byte(name)) != nil {
		return nil
	}
	return b.Put([]byte(name), mustJSON(rec))
}

// RebuildNameIndex repopulates both upper-case name indexes from their sources.
func RebuildNameIndex(tx *bolt.Tx) error {
	for _, pair := range nameIndexes {
		if err := tx.DeleteBucket([]byte(pair[1])); err != nil && err != bolt.ErrBucketNotFound {
			return err
		}
		ub, err := tx.CreateBucketIfNotExists([]byte(pair[1]))
		if err != nil {
			return err
		}
		c := tx.Bucket([]byte(pair[0])).Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			if len(k) == 0 {
				continue
			}
			if err := ub.Put(nameIndexEntryKey(string(k)), []byte{}); err != nil {
				return err
			}
		}
	}
	return tx.Bucket([]byte("meta")).Put([]byte(nameIndexKey), []byte(strconv.Itoa(NameIndexVersion)))
}

func nameIndexUpToDate(tx *bolt.Tx) bool {
	meta := tx.Bucket([]byte("meta"))
	if string(meta.Get([]byte(nameIndexKey))) != strconv.Itoa(NameIndexVersion) {
		return false
	}
	for _, pair := range nameIndexes {
		if Count(tx, pair[0]) != Count(tx, pair[1]) {
			return false
		}
	}
	return true
}

func NowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

type bookRefs struct {
	authors []string
	genres  []string
	series  []SeriesRef
}

func BackfillBookRefs(tx *bolt.Tx) (int, error) {
	byUID := map[string]*bookRefs{}
	get := func(uidKey string) *bookRefs {
		a := byUID[uidKey]
		if a == nil {
			a = &bookRefs{}
			byUID[uidKey] = a
		}
		return a
	}
	c := tx.Bucket([]byte("author_books")).Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		if i := bytes.IndexByte(k, 0); i > 0 {
			a := get(string(k[i+1:]))
			a.authors = append(a.authors, string(k[:i]))
		}
	}
	c = tx.Bucket([]byte("genre_books")).Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		if i := bytes.IndexByte(k, 0); i > 0 {
			a := get(string(k[i+1:]))
			a.genres = append(a.genres, string(k[:i]))
		}
	}
	c = tx.Bucket([]byte("series_books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if i := bytes.IndexByte(k, 0); i > 0 {
			no, _ := strconv.Atoi(string(v))
			a := get(string(k[i+1:]))
			a.series = append(a.series, SeriesRef{Ser: string(k[:i]), No: no})
		}
	}
	updated := 0
	c = tx.Bucket([]byte("books")).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var b Book
		if err := json.Unmarshal(v, &b); err != nil {
			continue
		}
		a := byUID[string(k)]
		if a == nil {
			continue
		}
		changed := false
		if len(b.Authors) == 0 && len(a.authors) > 0 {
			b.Authors = a.authors
			changed = true
		}
		if len(b.Genres) == 0 && len(a.genres) > 0 {
			b.Genres = a.genres
			changed = true
		}
		if len(b.Series) == 0 && len(a.series) > 0 {
			b.Series = a.series
			changed = true
		}
		if changed {
			if err := PutBook(tx, b); err != nil {
				return updated, err
			}
			updated++
		}
	}
	return updated, nil
}
