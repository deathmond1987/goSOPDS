package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/store"
)

func mkUser(t *testing.T, st *store.Store, name, pw string, isAdmin bool) {
	t.Helper()
	if _, err := auth.EnsureUser(st, name, pw, isAdmin); err != nil {
		t.Fatal(err)
	}
}

func loginCookie(t *testing.T, srv *Server, username, password string) *http.Cookie {
	t.Helper()
	req := loginReqBody(t, srv, username, password)
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login code = %d: %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatal("session cookie missing")
	return nil
}

func loginReqBody(t *testing.T, srv *Server, username, password string) *http.Request {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
	return httptest.NewRequest("POST", "/api/login", strings.NewReader(string(raw)))
}

func doReqCookie(t *testing.T, srv *Server, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, rdr)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

func setAuthSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoginLogoutSession(t *testing.T) {
	st, srv := seedStore(t)
	mkUser(t, st, "reader", "secret1", false)
	if w := doReqCookie(t, srv, "POST", "/api/login", map[string]string{"username": "reader", "password": "wrong"}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong pw code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "POST", "/api/login", map[string]string{"username": "nobody", "password": "secret1"}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user code = %d", w.Code)
	}
	if w := doGet(t, srv, "/api/login"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/login code = %d", w.Code)
	}
	c := loginCookie(t, srv, "reader", "secret1")
	var sess struct {
		Authenticated bool   `json:"authenticated"`
		Username      string `json:"username"`
		IsAdmin       bool   `json:"is_admin"`
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/session", nil, c), &sess)
	if !sess.Authenticated || sess.Username != "reader" || sess.IsAdmin {
		t.Fatalf("session = %+v", sess)
	}
	decode(t, doGet(t, srv, "/api/session"), &sess)
	if sess.Authenticated {
		t.Fatal("anonymous session authenticated")
	}
	if w := doReqCookie(t, srv, "POST", "/api/logout", nil, c); w.Code != http.StatusOK {
		t.Fatalf("logout code = %d", w.Code)
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/session", nil, c), &sess)
	if sess.Authenticated {
		t.Fatal("session alive after logout")
	}
}

func TestLoginInactiveUser(t *testing.T) {
	st, srv := seedStore(t)
	mkUser(t, st, "reader", "secret1", false)
	err := st.Update(func(tx *bolt.Tx) error {
		u, _ := auth.GetStoredUser(tx, "reader")
		u.IsActive = false
		return auth.PutStoredUser(tx, u)
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := doReqCookie(t, srv, "POST", "/api/login", map[string]string{"username": "reader", "password": "secret1"}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("inactive login code = %d", w.Code)
	}
}

func TestShelvesAPI(t *testing.T) {
	st, srv := seedStore(t)
	mkUser(t, st, "reader", "secret1", false)
	c := loginCookie(t, srv, "reader", "secret1")
	if w := doReqCookie(t, srv, "GET", "/api/shelves", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous shelves code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "POST", "/api/shelves", map[string]any{"uid": 1}, c); w.Code != http.StatusOK {
		t.Fatalf("add code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "POST", "/api/shelves", map[string]any{"uid": 0}, c); w.Code != http.StatusBadRequest {
		t.Fatalf("zero uid code = %d", w.Code)
	}
	var shelf struct {
		Items []auth.ShelfEntry `json:"items"`
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/shelves", nil, c), &shelf)
	if len(shelf.Items) != 1 || shelf.Items[0].UID != 1 || shelf.Items[0].Readtime == "" {
		t.Fatalf("shelf = %+v", shelf)
	}
	if w := doReqCookie(t, srv, "DELETE", "/api/shelves/abc", nil, c); w.Code != http.StatusBadRequest {
		t.Fatalf("bad uid delete code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "GET", "/api/shelves/1", nil, c); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET shelf item code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "DELETE", "/api/shelves/1", nil, c); w.Code != http.StatusOK {
		t.Fatalf("delete code = %d", w.Code)
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/shelves", nil, c), &shelf)
	if len(shelf.Items) != 0 {
		t.Fatalf("shelf after delete = %+v", shelf)
	}
	for _, uid := range []uint64{2, 3} {
		if w := doReqCookie(t, srv, "POST", "/api/shelves", map[string]any{"uid": uid}, c); w.Code != http.StatusOK {
			t.Fatalf("add %d code = %d", uid, w.Code)
		}
	}
	if w := doReqCookie(t, srv, "GET", "/api/shelves/clear", nil, c); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET clear code = %d", w.Code)
	}
	var clr struct {
		OK      bool `json:"ok"`
		Removed int  `json:"removed"`
	}
	decode(t, doReqCookie(t, srv, "POST", "/api/shelves/clear", nil, c), &clr)
	if !clr.OK || clr.Removed != 2 {
		t.Fatalf("clear = %+v", clr)
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/shelves", nil, c), &shelf)
	if len(shelf.Items) != 0 {
		t.Fatalf("shelf after clear = %+v", shelf)
	}
}

func TestBooksShelfSearch(t *testing.T) {
	st, srv := seedStore(t)
	mkUser(t, st, "reader", "secret1", false)
	c := loginCookie(t, srv, "reader", "secret1")
	err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		entries := map[uint64]string{
			1: "2026-01-01T00:00:00Z",
			2: "2026-02-01T00:00:00Z",
			4: "2026-03-01T00:00:00Z",
		}
		for uid, ts := range entries {
			if err := b.Put([]byte("reader\x00"+string(store.UIDKey(uid))), []byte(ts)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var resp booksResponse
	decode(t, doReqCookie(t, srv, "GET", "/api/books?searchtype=u", nil, c), &resp)
	if resp.Total != 2 {
		t.Fatalf("total = %d (uid 4 avail=0 must be skipped)", resp.Total)
	}
	if len(resp.Items) != 2 || resp.Items[0].UID != 2 || resp.Items[1].UID != 1 {
		t.Fatalf("items = %+v", resp.Items)
	}
	if resp.Items[0].ReadTime != "2026-02-01T00:00:00Z" {
		t.Fatalf("readtime = %q", resp.Items[0].ReadTime)
	}
	if w := doGet(t, srv, "/api/books?searchtype=u"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous shelf code = %d", w.Code)
	}
	setAuthSetting(t, st, "GOSOPDS_AUTH", "false")
	decode(t, doGet(t, srv, "/api/books?searchtype=u"), &resp)
	if resp.Total != 0 || len(resp.Items) != 0 {
		t.Fatalf("auth-off shelf = %+v", resp)
	}
}

func TestBookOnShelf(t *testing.T) {
	st, srv := seedStore(t)
	mkUser(t, st, "reader", "secret1", false)
	c := loginCookie(t, srv, "reader", "secret1")
	if err := auth.AddToShelf(st, "reader", 1); err != nil {
		t.Fatal(err)
	}
	var resp bookResponse
	decode(t, doReqCookie(t, srv, "GET", "/api/book/1", nil, c), &resp)
	if !resp.Book.OnShelf || resp.Book.ReadTime == "" {
		t.Fatalf("book = %+v", resp.Book)
	}
	var anon bookResponse
	decode(t, doGet(t, srv, "/api/book/2"), &anon)
	if anon.Book.OnShelf {
		t.Fatal("anonymous sees on_shelf")
	}
	var other bookResponse
	decode(t, doReqCookie(t, srv, "GET", "/api/book/2", nil, c), &other)
	if other.Book.OnShelf {
		t.Fatal("wrong book on_shelf")
	}
}

func TestAdminGate(t *testing.T) {
	st, srv := seedStore(t)
	if w := doGet(t, srv, "/api/admin/settings"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous settings code = %d", w.Code)
	}
	if w := doGet(t, srv, "/api/admin/users"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous users code = %d", w.Code)
	}
	mkUser(t, st, "plain", "secret1", false)
	c := loginCookie(t, srv, "plain", "secret1")
	if w := doReqCookie(t, srv, "GET", "/api/admin/settings", nil, c); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin settings code = %d", w.Code)
	}
	if w := doReqCookie(t, srv, "PUT", "/api/admin/users/plain", map[string]any{"is_admin": true}, c); w.Code != http.StatusForbidden {
		t.Fatalf("self-promotion code = %d", w.Code)
	}
	mkUser(t, st, "root", "rootpw1", true)
	ac := loginCookie(t, srv, "root", "rootpw1")
	var stResp struct {
		Items []map[string]any `json:"items"`
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/admin/settings", nil, ac), &stResp)
	if len(stResp.Items) == 0 {
		t.Fatal("settings list empty")
	}
	var uResp struct {
		Items []struct {
			Username string `json:"username"`
		} `json:"items"`
	}
	decode(t, doReqCookie(t, srv, "GET", "/api/admin/users", nil, ac), &uResp)
	if len(uResp.Items) != 2 {
		t.Fatalf("users = %+v", uResp.Items)
	}
}
