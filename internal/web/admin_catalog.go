package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

var errParentMissing = errors.New("parent missing")

type adminCatalogItem struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Parent  string `json:"parent"`
	CatType int    `json:"cat_type"`
	Size    int64  `json:"size"`
	Books   int    `json:"books"`
}

func (s *Server) handleAdminCatalog(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.adminCatalogList(w)
	case http.MethodPost:
		s.adminCatalogCreate(w, r)
	case http.MethodDelete:
		s.adminCatalogDelete(w, r)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) adminCatalogList(w http.ResponseWriter) {
	var items []adminCatalogItem
	_ = s.st.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("catalog")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var n store.CatalogNode
			if json.Unmarshal(v, &n) != nil {
				continue
			}
			items = append(items, adminCatalogItem{
				Path: n.Path, Name: n.Name, Parent: n.Parent,
				CatType: n.CatType, Size: n.Size,
				Books: m2mCount(tx, "cat_books", n.Path),
			})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
		return nil
	})
	if items == nil {
		items = []adminCatalogItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type adminCatalogCreateReq struct {
	Parent  string `json:"parent"`
	Name    string `json:"name"`
	CatType int    `json:"cat_type"`
}

func (s *Server) adminCatalogCreate(w http.ResponseWriter, r *http.Request) {
	var req adminCatalogCreateReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		writeErr(w, http.StatusBadRequest, "invalid name")
		return
	}
	parent := strings.TrimSpace(req.Parent)
	if parent == "" {
		parent = "."
	}
	target := name
	if parent != "." {
		target = parent + "/" + name
	}
	if parent != "." && path.Clean(parent) != parent {
		writeErr(w, http.StatusBadRequest, "invalid parent")
		return
	}
	catType := req.CatType
	if catType < 0 {
		catType = store.CatNormal
	}
	var exists bool
	err := s.st.Update(func(tx *bolt.Tx) error {
		if _, ok := store.GetCatalogNode(tx, target); ok {
			exists = true
			return nil
		}
		if _, ok := store.GetCatalogNode(tx, parent); !ok && parent != "." {
			return errParentMissing
		}
		return store.EnsureCatalogPath(tx, target, catType, 0, false)
	})
	if err != nil {
		if errors.Is(err, errParentMissing) {
			writeErr(w, http.StatusBadRequest, "parent catalog not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	if exists {
		writeErr(w, http.StatusConflict, "catalog node already exists")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": target})
}

func (s *Server) adminCatalogDelete(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("path"))
	if target == "" || target == "." {
		writeErr(w, http.StatusBadRequest, "path required")
		return
	}
	var notFound, hasChildren, hasBooks bool
	err := s.st.Update(func(tx *bolt.Tx) error {
		if _, ok := store.GetCatalogNode(tx, target); !ok {
			notFound = true
			return nil
		}
		hasBooks = m2mCount(tx, "cat_books", target) > 0
		c := tx.Bucket([]byte("catalog")).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var n store.CatalogNode
			if json.Unmarshal(v, &n) == nil && n.Path != target && n.Parent == target {
				hasChildren = true
				break
			}
		}
		if hasBooks || hasChildren {
			return nil
		}
		return tx.Bucket([]byte("catalog")).Delete([]byte(target))
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	switch {
	case notFound:
		writeErr(w, http.StatusNotFound, "catalog node not found")
	case hasBooks || hasChildren:
		writeErr(w, http.StatusConflict, "catalog node not empty")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": target})
	}
}
