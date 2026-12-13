package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/search"
	"gosopds/internal/store"
)

var errCatNotFound = errors.New("catalog not found")

type catalogNodeItem struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Parent  string `json:"parent"`
	CatType int    `json:"cat_type"`
	Size    int64  `json:"size"`
}

type crumbItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type catalogResponse struct {
	Cat         catalogNodeItem   `json:"cat"`
	Breadcrumbs []crumbItem       `json:"breadcrumbs"`
	Children    []catalogNodeItem `json:"children"`
	Books       []bookItem        `json:"books"`
	TotalBooks  int               `json:"total_books"`
	Page        int               `json:"page"`
	Pages       int               `json:"pages"`
	Limit       int               `json:"limit"`
}

func nameOrPath(n store.CatalogNode) string {
	if n.Name != "" {
		return n.Name
	}
	return n.Path
}

func (s *Server) catalogCrumbs(tx *bolt.Tx, path string) []crumbItem {
	crumbs := []crumbItem{}
	cur := path
	for i := 0; i < 128; i++ {
		n, ok := store.GetCatalogNode(tx, cur)
		if !ok {
			break
		}
		crumbs = append(crumbs, crumbItem{Name: nameOrPath(n), Path: n.Path})
		if cur == "." || n.Parent == "" || n.Parent == cur {
			break
		}
		cur = n.Parent
	}
	for i, j := 0, len(crumbs)-1; i < j; i, j = i+1, j-1 {
		crumbs[i], crumbs[j] = crumbs[j], crumbs[i]
	}
	return crumbs
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cat := q.Get("cat")
	if cat == "" {
		cat = "."
	}
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	set := loadWebSettings(s.st)
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = set.maxItems
	}
	if limit > set.splitItems {
		limit = set.splitItems
	}
	var (
		node     store.CatalogNode
		found    bool
		children []catalogNodeItem
		books    []store.Book
		total    int
		crumbs   []crumbItem
	)
	err := s.st.View(func(tx *bolt.Tx) error {
		node, found = store.GetCatalogNode(tx, cat)
		if !found {
			return errCatNotFound
		}
		c := tx.Bucket([]byte("catalog")).Cursor()
		addChild := func(v []byte) {
			var n store.CatalogNode
			if json.Unmarshal(v, &n) != nil {
				return
			}
			if n.Parent == cat && n.Path != cat {
				children = append(children, catalogNodeItem{n.Path, nameOrPath(n), n.Parent, n.CatType, n.Size})
			}
		}
		if cat == "." {
			for k, v := c.First(); k != nil; k, v = c.Next() {
				addChild(v)
			}
		} else {
			prefix := []byte(cat + "/")
			for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
				addChild(v)
			}
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name < children[j].Name })
		var pb []store.Book
		var tp, cp int
		pb, tp, cp, cerr := search.CatalogBooksPage(tx, cat, page, limit)
		books, total, page = pb, tp, cp
		if cerr != nil {
			return cerr
		}
		crumbs = s.catalogCrumbs(tx, cat)
		return nil
	})
	if errors.Is(err, errCatNotFound) {
		writeErr(w, http.StatusNotFound, "catalog not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	pages := (total + limit - 1) / limit
	pageBooks := books
	resp := catalogResponse{
		Cat:         catalogNodeItem{node.Path, nameOrPath(node), node.Parent, node.CatType, node.Size},
		Breadcrumbs: crumbs,
		Children:    children,
		Books:       []bookItem{},
		TotalBooks:  total, Page: page, Pages: pages, Limit: limit,
	}
	if resp.Children == nil {
		resp.Children = []catalogNodeItem{}
	}
	_ = s.st.View(func(tx *bolt.Tx) error {
		for _, b := range pageBooks {
			resp.Books = append(resp.Books, s.makeItem(tx, b, set))
		}
		return nil
	})
	writeJSON(w, http.StatusOK, resp)
}
