package web

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/store"
)

type userRec struct {
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
	IsActive bool   `json:"is_active"`
	Created  string `json:"created"`
}

type storedUser = auth.StoredUser

type adminUserCreateReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	IsAdmin  bool   `json:"is_admin"`
}

type adminUserUpdateReq struct {
	Password *string `json:"password,omitempty"`
	IsAdmin  *bool   `json:"is_admin,omitempty"`
	IsActive *bool   `json:"is_active,omitempty"`
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var items []userRec
		_ = s.st.View(func(tx *bolt.Tx) error {
			c := tx.Bucket([]byte("users")).Cursor()
			for k, v := c.First(); k != nil; k, v = c.Next() {
				var u storedUser
				if json.Unmarshal(v, &u) != nil {
					continue
				}
				items = append(items, userRec{
					Username: u.Username, IsAdmin: u.IsAdmin,
					IsActive: u.IsActive, Created: u.Created,
				})
			}
			sort.Slice(items, func(i, j int) bool { return items[i].Username < items[j].Username })
			return nil
		})
		if items == nil {
			items = []userRec{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req adminUserCreateReq
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		req.Username = strings.TrimSpace(req.Username)
		if !auth.ValidUsername(req.Username) {
			writeErr(w, http.StatusBadRequest, "invalid username")
			return
		}
		if len(req.Password) < 4 {
			writeErr(w, http.StatusBadRequest, "password too short")
			return
		}
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "hash error")
			return
		}
		var exists bool
		err = s.st.Update(func(tx *bolt.Tx) error {
			if _, ok := auth.GetStoredUser(tx, req.Username); ok {
				exists = true
				return nil
			}
			return auth.PutStoredUser(tx, storedUser{
				Username: req.Username, PasswordHash: hash,
				IsAdmin: req.IsAdmin, IsActive: true,
				Created: store.NowRFC3339(),
			})
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "store error")
			return
		}
		if exists {
			writeErr(w, http.StatusConflict, "user already exists")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": req.Username})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAdminUsersItem(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/admin/users/"))
	if name == "" {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var req adminUserUpdateReq
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if req.Password != nil && len(*req.Password) < 4 {
			writeErr(w, http.StatusBadRequest, "password too short")
			return
		}
		var notFound, lastAdmin bool
		err := s.st.Update(func(tx *bolt.Tx) error {
			u, ok := auth.GetStoredUser(tx, name)
			if !ok {
				notFound = true
				return nil
			}
			demoting := (req.IsAdmin != nil && !*req.IsAdmin) || (req.IsActive != nil && !*req.IsActive)
			if demoting && u.IsAdmin && u.IsActive && countOtherActiveAdmins(tx, name) == 0 {
				lastAdmin = true
				return nil
			}
			if req.Password != nil {
				h, err := auth.HashPassword(*req.Password)
				if err != nil {
					return err
				}
				u.PasswordHash = h
			}
			if req.IsAdmin != nil {
				u.IsAdmin = *req.IsAdmin
			}
			if req.IsActive != nil {
				u.IsActive = *req.IsActive
			}
			if err := auth.PutStoredUser(tx, u); err != nil {
				return err
			}
			if req.Password != nil {
				return auth.DeleteUserSessions(tx, name)
			}
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "store error")
			return
		}
		if notFound {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		if lastAdmin {
			writeErr(w, http.StatusBadRequest, "cannot demote or deactivate the last admin")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": name})
	case http.MethodDelete:
		var notFound, lastAdmin bool
		err := s.st.Update(func(tx *bolt.Tx) error {
			u, ok := auth.GetStoredUser(tx, name)
			if !ok {
				notFound = true
				return nil
			}
			if u.IsAdmin && u.IsActive && countOtherActiveAdmins(tx, name) == 0 {
				lastAdmin = true
				return nil
			}
			if err := tx.Bucket([]byte("users")).Delete([]byte(name)); err != nil {
				return err
			}
			if err := auth.DeleteUserSessions(tx, name); err != nil {
				return err
			}
			return auth.DeleteUserShelves(tx, name)
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "store error")
			return
		}
		if notFound {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		if lastAdmin {
			writeErr(w, http.StatusBadRequest, "cannot delete the last admin")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": name})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func countOtherActiveAdmins(tx *bolt.Tx, except string) int {
	n := 0
	_ = tx.Bucket([]byte("users")).ForEach(func(k, v []byte) error {
		var u auth.StoredUser
		if json.Unmarshal(v, &u) != nil {
			return nil
		}
		if string(k) != except && u.IsAdmin && u.IsActive {
			n++
		}
		return nil
	})
	return n
}
