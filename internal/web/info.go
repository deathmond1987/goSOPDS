package web

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/store"
	"gosopds/internal/version"
)

type infoStats struct {
	Books    int64  `json:"books"`
	Authors  int64  `json:"authors"`
	Genres   int64  `json:"genres"`
	Series   int64  `json:"series"`
	Catalogs int64  `json:"catalogs"`
	LastScan string `json:"lastscan"`
}

type randomBook struct {
	UID        uint64   `json:"uid"`
	Title      string   `json:"title"`
	Authors    []string `json:"authors"`
	Annotation string   `json:"annotation"`
	Cover      bool     `json:"cover"`
}

type infoResponse struct {
	Title       string        `json:"title"`
	Subtitle    string        `json:"subtitle"`
	Version     string        `json:"version"`
	Auth        bool          `json:"auth"`
	MaxItems    int           `json:"maxitems"`
	SplitItems  int           `json:"splititems"`
	DoublesHide bool          `json:"doubles_hide"`
	Fb2toepub   bool          `json:"fb2toepub"`
	Fb2tomobi   bool          `json:"fb2tomobi"`
	Nozip       []string      `json:"nozip"`
	Scripts     []scriptEntry `json:"scripts"`
	Stats       infoStats     `json:"stats"`
	RandomBook  *randomBook   `json:"random_book"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	set := loadWebSettings(s.st)
	resp := infoResponse{
		Title: set.title, Subtitle: set.subtitle, Version: version.Value,
		Auth:     auth.AuthEnabled(s.st),
		MaxItems: set.maxItems, SplitItems: set.splitItems, DoublesHide: set.doublesHide,
		Fb2toepub: set.fb2toepubPath != "", Fb2tomobi: set.fb2tomobiPath != "", Nozip: nozipFormats,
		Scripts: scriptMenu,
	}
	var pick store.Book
	var havePick bool
	_ = s.st.View(func(tx *bolt.Tx) error {
		get := func(name string) int64 {
			if c, ok := store.GetCounter(tx, name); ok {
				return c.Value
			}
			return 0
		}
		resp.Stats = infoStats{
			Books: get("allbooks"), Authors: get("allauthors"), Genres: get("allgenres"),
			Series: get("allseries"), Catalogs: get("allcatalogs"),
		}
		var lastScan []byte
		if b := tx.Bucket([]byte("meta")); b != nil {
			if v := b.Get([]byte("last_scan")); v != nil {
				lastScan = append([]byte(nil), v...)
			}
		}
		resp.Stats.LastScan = string(lastScan)
		pick, havePick = randomAvailBook(tx)
		return nil
	})
	if havePick {
		s.ensureAnnotations([]store.Book{pick})
		b := pick
		resp.RandomBook = &randomBook{
			UID: b.UID, Title: b.Title, Authors: b.Authors,
			Annotation: b.Annotation, Cover: s.cv.HasCover(b.UID),
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func randomAvailBook(tx *bolt.Tx) (store.Book, bool) {
	bc := tx.Bucket([]byte("books"))
	if bc == nil {
		return store.Book{}, false
	}
	var nextUID int64
	if meta := tx.Bucket([]byte("meta")); meta != nil {
		if v := meta.Get([]byte("next_uid")); v != nil {
			nextUID, _ = strconv.ParseInt(string(v), 10, 64)
		}
	}
	if nextUID > 1 {
		c := bc.Cursor()
		for i := 0; i < 32; i++ {
			uid := uint64(rand.Int63n(nextUID)) + 1
			k, v := c.Seek(store.UIDKey(uid))
			if k == nil {
				continue
			}
			var b store.Book
			if json.Unmarshal(v, &b) != nil || b.UID != uid || b.Avail == 0 {
				continue
			}
			return b, true
		}
	}
	c := bc.Cursor()
	k, v := c.First()
	for n := 0; k != nil && n < 5000; k, v = c.Next() {
		n++
		var b store.Book
		if json.Unmarshal(v, &b) == nil && b.Avail != 0 {
			return b, true
		}
	}
	return store.Book{}, false
}
