package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/auth"
	"gosopds/internal/config"
	"gosopds/internal/settings"
	"gosopds/internal/store"
)

const adminTestUser = "root"

func adminCookie(t *testing.T, srv *Server) string {
	t.Helper()
	err := srv.st.Update(func(tx *bolt.Tx) error {
		if _, ok := auth.GetStoredUser(tx, adminTestUser); ok {
			return nil
		}
		h, err := auth.HashPassword("rootpw1")
		if err != nil {
			return err
		}
		return auth.PutStoredUser(tx, auth.StoredUser{
			Username: adminTestUser, PasswordHash: h,
			IsAdmin: true, IsActive: true, Created: store.NowRFC3339(),
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(srv.st, adminTestUser)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func doGetAdmin(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: adminCookie(t, srv)})
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

func doReqAdmin(t *testing.T, srv *Server, method, path string, body any) *httptest.ResponseRecorder {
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
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: adminCookie(t, srv)})
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

func doReq(t *testing.T, srv *Server, method, path string, body any) *httptest.ResponseRecorder {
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
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

type settingItem struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Default  string `json:"default"`
	Type     string `json:"type"`
	Desc     string `json:"desc"`
	Restart  bool   `json:"restart"`
	Secret   bool   `json:"secret"`
	Modified bool   `json:"modified"`
}

type settingsResp struct {
	Items []settingItem `json:"items"`
}

func findSetting(t *testing.T, resp settingsResp, key string) settingItem {
	t.Helper()
	for _, it := range resp.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("setting %s not found", key)
	return settingItem{}
}

func TestAdminSettingsListPutReset(t *testing.T) {
	_, srv := seedStore(t)
	var resp settingsResp
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	if len(resp.Items) != len(settings.Registry) {
		t.Fatalf("items = %d, want %d", len(resp.Items), len(settings.Registry))
	}
	it := findSetting(t, resp, "GOSOPDS_TITLE")
	if it.Value != "HomeLib" || it.Modified || it.Restart || it.Type != "string" {
		t.Fatalf("GOSOPDS_TITLE = %+v", it)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_TITLE", "value": "Моя библиотека"}); w.Code != http.StatusOK {
		t.Fatalf("put code = %d: %s", w.Code, w.Body.String())
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	it = findSetting(t, resp, "GOSOPDS_TITLE")
	if it.Value != "Моя библиотека" || !it.Modified {
		t.Fatalf("after put = %+v", it)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "NOPE", "value": "x"}); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown key code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_MAXITEMS", "value": "abc"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad int code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_COVER_QUALITY", "value": "200"}); w.Code != http.StatusBadRequest {
		t.Fatalf("quality range code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_DOUBLES_HIDE", "value": "yes"}); w.Code != http.StatusOK {
		t.Fatalf("bool code = %d", w.Code)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	it = findSetting(t, resp, "GOSOPDS_DOUBLES_HIDE")
	if it.Value != "true" || it.Modified {
		t.Fatalf("bool normalized = %+v", it)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/settings?key=GOSOPDS_TITLE", nil); w.Code != http.StatusOK {
		t.Fatalf("reset code = %d", w.Code)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	it = findSetting(t, resp, "GOSOPDS_TITLE")
	if it.Value != "HomeLib" || it.Modified {
		t.Fatalf("after reset = %+v", it)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/settings?key=NOPE", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("reset unknown code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/settings", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post code = %d", w.Code)
	}
}

func TestAdminSettingsTelebotKeys(t *testing.T) {
	_, srv := seedStore(t)
	var resp settingsResp
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	for _, key := range []string{
		"GOSOPDS_TELEBOT_ENABLE",
		"GOSOPDS_TELEBOT_API_TOKEN",
		"GOSOPDS_TELEBOT_API_BASE",
		"GOSOPDS_TELEBOT_ALLOWED_USERS",
		"GOSOPDS_TELEBOT_MAXSEARCHRESULTS",
		"GOSOPDS_TELEBOT_BOOKSPERPAGE",
		"GOSOPDS_TELEBOT_MAXFILESIZE",
		"GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH",
	} {
		if it := findSetting(t, resp, key); it.Restart {
			t.Fatalf("%s must apply without restart: %+v", key, it)
		}
	}
	for _, kv := range [][2]string{
		{"GOSOPDS_TELEBOT_BOOKSPERPAGE", "7"},
		{"GOSOPDS_TELEBOT_ENABLE", "false"},
		{"GOSOPDS_TELEBOT_API_TOKEN", "secret123"},
	} {
		if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": kv[0], "value": kv[1]}); w.Code != http.StatusOK {
			t.Fatalf("put %s: %d", kv[0], w.Code)
		}
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_TELEBOT_API_TOKEN", "value": "   "}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty secret code = %d", w.Code)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	if it := findSetting(t, resp, "GOSOPDS_TELEBOT_API_TOKEN"); it.Value != "" || !it.Modified || !it.Secret {
		t.Fatalf("token must stay masked: %+v", it)
	}
	if it := findSetting(t, resp, "GOSOPDS_TELEBOT_BOOKSPERPAGE"); it.Value != "7" {
		t.Fatalf("books per page = %+v", it)
	}
	if it := findSetting(t, resp, "GOSOPDS_TELEBOT_ENABLE"); it.Value != "false" {
		t.Fatalf("enable = %+v", it)
	}
	var putResp struct {
		OK    bool   `json:"ok"`
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	decode(t, doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_TELEBOT_API_TOKEN", "value": "secret456"}), &putResp)
	if putResp.Key != "GOSOPDS_TELEBOT_API_TOKEN" || putResp.Value != "" {
		t.Fatalf("put response must not echo secret: %+v", putResp)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/settings?key=GOSOPDS_TELEBOT_API_TOKEN", nil); w.Code != http.StatusOK {
		t.Fatalf("reset token code = %d", w.Code)
	}
}

func TestAdminSettingsOverride(t *testing.T) {
	st, srv := seedStore(t)
	for _, kv := range [][2]string{
		{"GOSOPDS_SCAN_WORKERS", "7"},
		{"GOSOPDS_COVER_THUMB_SIZE", "400"},
		{"GOSOPDS_ROOT_LIB", "/x"},
		{"GOSOPDS_INPX_ENABLE", "false"},
		{"GOSOPDS_COVER_QUALITY", "90"},
	} {
		if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": kv[0], "value": kv[1]}); w.Code != http.StatusOK {
			t.Fatalf("put %s: %d", kv[0], w.Code)
		}
	}
	cfg := config.Config{ScanWorkers: 4, CoverThumbSize: 300, RootLib: "/library", InpxEnable: true, CoverQuality: 75}
	ApplyConfigOverrides(&cfg, st)
	if cfg.ScanWorkers != 7 || cfg.CoverThumbSize != 400 || cfg.RootLib != "/x" || cfg.InpxEnable || cfg.CoverQuality != 90 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestParseBoolSettingLenient(t *testing.T) {
	if !parseBoolSetting("GOSOPDS_TEST", "yes", false) {
		t.Error("yes must be true")
	}
	if parseBoolSetting("GOSOPDS_TEST", "no", true) {
		t.Error("no must be false")
	}
	if !parseBoolSetting("GOSOPDS_TEST", " ON ", false) {
		t.Error("on must be true")
	}
	if parseBoolSetting("GOSOPDS_TEST", "Off", true) {
		t.Error("off must be false")
	}
	if !parseBoolSetting("GOSOPDS_TEST", "garbage", true) {
		t.Error("garbage must keep default true")
	}
	if parseBoolSetting("GOSOPDS_TEST", "1x", false) {
		t.Error("garbage must keep default false")
	}
}

func TestSeedConverterSettings(t *testing.T) {
	st, _ := seedStore(t)
	SeedConverterSettings(st)
	if _, ok := settingValue(st, "GOSOPDS_FB2TOEPUB"); ok {
		t.Fatal("seeded without env")
	}
	t.Setenv("GOSOPDS_FB2TOEPUB", "/opt/convert/fb2c/fb2epub")
	SeedConverterSettings(st)
	if v, ok := settingValue(st, "GOSOPDS_FB2TOEPUB"); !ok || v != "/opt/convert/fb2c/fb2epub" {
		t.Fatalf("epub seed = %q, ok = %v", v, ok)
	}
	if _, ok := settingValue(st, "GOSOPDS_FB2TOMOBI"); ok {
		t.Fatal("mobi seeded without env")
	}
	t.Setenv("GOSOPDS_FB2TOMOBI", "/opt/convert/fb2c/fb2mobi")
	SeedConverterSettings(st)
	if v, ok := settingValue(st, "GOSOPDS_FB2TOMOBI"); !ok || v != "/opt/convert/fb2c/fb2mobi" {
		t.Fatalf("mobi seed = %q, ok = %v", v, ok)
	}
	t.Setenv("GOSOPDS_FB2TOEPUB", "/other/conv")
	SeedConverterSettings(st)
	if v, _ := settingValue(st, "GOSOPDS_FB2TOEPUB"); v != "/opt/convert/fb2c/fb2epub" {
		t.Fatalf("existing setting overwritten = %q", v)
	}
}

type adminBooksResp struct {
	Searchtype string `json:"searchtype"`
	Page       int    `json:"page"`
	Pages      int    `json:"pages"`
	Total      int    `json:"total"`
	Items      []struct {
		UID   uint64 `json:"uid"`
		Title string `json:"title"`
		Avail int    `json:"avail"`
		Path  string `json:"path"`
		Cat   string `json:"catalog"`
	} `json:"items"`
}

func TestAdminBooksList(t *testing.T) {
	_, srv := seedStore(t)
	var resp adminBooksResp
	decode(t, doGetAdmin(t, srv, "/api/admin/books"), &resp)
	if resp.Total != 7 || len(resp.Items) != 7 {
		t.Fatalf("all: total=%d items=%d", resp.Total, len(resp.Items))
	}
	var hasDeleted bool
	for _, it := range resp.Items {
		if it.UID == 4 && it.Avail == 0 {
			hasDeleted = true
		}
	}
	if !hasDeleted {
		t.Fatal("avail=0 book missing from admin list")
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=m&searchterms=война"), &resp)
	if resp.Total != 2 {
		t.Fatalf("search m total = %d", resp.Total)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?a=1&page=999"), &resp)
	if resp.Page != resp.Pages || resp.Pages < 1 {
		t.Fatalf("clamp: page=%d pages=%d", resp.Page, resp.Pages)
	}
	if w := doGetAdmin(t, srv, "/api/admin/books?searchtype=x"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad searchtype code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/books", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post code = %d", w.Code)
	}
}

func TestAdminBookUpdateDelete(t *testing.T) {
	st, srv := seedStore(t)
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/7", map[string]any{"title": "Заметки"}); w.Code != http.StatusOK {
		t.Fatalf("retitle code = %d: %s", w.Code, w.Body.String())
	}
	var resp adminBooksResp
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=m&searchterms=аннот"), &resp)
	if resp.Total != 0 {
		t.Fatalf("old title still indexed: %d", resp.Total)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=m&searchterms=замет"), &resp)
	if resp.Total != 1 || resp.Items[0].UID != 7 {
		t.Fatalf("new title not indexed: %+v", resp.Items)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/7", map[string]any{"title": "  "}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty title code = %d", w.Code)
	}
	var single struct {
		Book struct {
			Title      string `json:"title"`
			Annotation string `json:"annotation"`
			Avail      int    `json:"avail"`
		} `json:"book"`
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/book/7"), &single)
	if single.Book.Title != "Заметки" {
		t.Fatalf("title = %q", single.Book.Title)
	}
	if w := doGetAdmin(t, srv, "/api/admin/book/999"); w.Code != http.StatusNotFound {
		t.Fatalf("missing book code = %d", w.Code)
	}
	allBooks := func() int64 {
		var n int64
		_ = st.View(func(tx *bolt.Tx) error {
			c, _ := store.GetCounter(tx, "allbooks")
			n = c.Value
			return nil
		})
		return n
	}
	if allBooks() != 6 {
		t.Fatalf("allbooks = %d", allBooks())
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/4", map[string]any{"avail": 1}); w.Code != http.StatusOK {
		t.Fatalf("avail up code = %d", w.Code)
	}
	if allBooks() != 7 {
		t.Fatalf("allbooks after avail up = %d", allBooks())
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/4", map[string]any{"avail": 3}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad avail code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/book/4", nil); w.Code != http.StatusOK {
		t.Fatalf("delete code = %d", w.Code)
	}
	if allBooks() != 6 {
		t.Fatalf("allbooks after delete = %d", allBooks())
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/book/4"), &single)
	if single.Book.Avail != 0 {
		t.Fatalf("avail = %d", single.Book.Avail)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/book/999", nil); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing code = %d", w.Code)
	}
}

type adminCatalogResp struct {
	Items []struct {
		Path    string `json:"path"`
		Name    string `json:"name"`
		Parent  string `json:"parent"`
		CatType int    `json:"cat_type"`
		Size    int64  `json:"size"`
		Books   int    `json:"books"`
	} `json:"items"`
}

func TestAdminCatalog(t *testing.T) {
	_, srv := seedStore(t)
	var resp adminCatalogResp
	decode(t, doGetAdmin(t, srv, "/api/admin/catalog"), &resp)
	var libBooks, subBooks int
	for _, it := range resp.Items {
		switch it.Path {
		case ".":
		case "Lib":
			libBooks = it.Books
		case "Lib/Sub":
			subBooks = it.Books
		}
	}
	if libBooks != 6 || subBooks != 1 {
		t.Fatalf("books: Lib=%d Sub=%d", libBooks, subBooks)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/catalog", map[string]any{"parent": "Lib", "name": "Manual"}); w.Code != http.StatusOK {
		t.Fatalf("create code = %d: %s", w.Code, w.Body.String())
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/catalog"), &resp)
	var found bool
	for _, it := range resp.Items {
		if it.Path == "Lib/Manual" && it.Parent == "Lib" {
			found = true
		}
	}
	if !found {
		t.Fatal("created node missing")
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/catalog", map[string]any{"parent": "Lib", "name": "Manual"}); w.Code != http.StatusConflict {
		t.Fatalf("dup code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/catalog", map[string]any{"parent": "Lib", "name": "a/b"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad name code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/catalog", map[string]any{"parent": "Nope", "name": "X"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad parent code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/catalog?path=Lib", nil); w.Code != http.StatusConflict {
		t.Fatalf("non-empty delete code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/catalog?path=Nope", nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing delete code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/catalog?path=.", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("root delete code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/catalog?path=Lib/Manual", nil); w.Code != http.StatusOK {
		t.Fatalf("leaf delete code = %d", w.Code)
	}
}

type usersResp struct {
	Items []struct {
		Username string `json:"username"`
		IsAdmin  bool   `json:"is_admin"`
		IsActive bool   `json:"is_active"`
		Created  string `json:"created"`
	} `json:"items"`
}

func TestAdminUsers(t *testing.T) {
	st, srv := seedStore(t)
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/users", map[string]any{"username": "admin1", "password": "secret1", "is_admin": true}); w.Code != http.StatusOK {
		t.Fatalf("create code = %d: %s", w.Code, w.Body.String())
	}
	var resp usersResp
	decode(t, doGetAdmin(t, srv, "/api/admin/users"), &resp)
	if len(resp.Items) != 2 || resp.Items[0].Username != "admin1" || !resp.Items[0].IsAdmin || !resp.Items[0].IsActive {
		t.Fatalf("list = %+v", resp.Items)
	}
	if w := doGetAdmin(t, srv, "/api/admin/users"); strings.Contains(w.Body.String(), "password_hash") {
		t.Fatal("password hash leaked")
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/users", map[string]any{"username": "admin1", "password": "secret1"}); w.Code != http.StatusConflict {
		t.Fatalf("dup code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/users", map[string]any{"username": "admin2", "password": "x"}); w.Code != http.StatusBadRequest {
		t.Fatalf("short pw code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPost, "/api/admin/users", map[string]any{"username": "a b", "password": "secret1"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad name code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/users/admin1", map[string]any{"is_active": false}); w.Code != http.StatusOK {
		t.Fatalf("update code = %d", w.Code)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/users"), &resp)
	if resp.Items[0].IsActive {
		t.Fatal("is_active not applied")
	}
	newPW := "newpass12"
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/users/admin1", map[string]any{"password": newPW}); w.Code != http.StatusOK {
		t.Fatalf("pw change code = %d", w.Code)
	}
	var hash string
	_ = st.View(func(tx *bolt.Tx) error {
		u, ok := auth.GetStoredUser(tx, "admin1")
		if !ok {
			t.Fatal("user missing")
		}
		hash = u.PasswordHash
		return nil
	})
	if !auth.VerifyPassword(hash, newPW) || auth.VerifyPassword(hash, "secret1") {
		t.Fatal("password hash mismatch")
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/users/nope", map[string]any{"is_active": true}); w.Code != http.StatusNotFound {
		t.Fatalf("update missing code = %d", w.Code)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/users/admin1", nil); w.Code != http.StatusOK {
		t.Fatalf("delete code = %d", w.Code)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/users"), &resp)
	if len(resp.Items) != 1 || resp.Items[0].Username != adminTestUser {
		t.Fatalf("after delete = %+v", resp.Items)
	}
	if w := doReqAdmin(t, srv, http.MethodDelete, "/api/admin/users/admin1", nil); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing code = %d", w.Code)
	}
}

func TestScanShedSettingsRegistryAndOverrides(t *testing.T) {
	st, _ := seedStore(t)
	for _, k := range []string{
		"GOSOPDS_SCAN_SCHEDULED", "GOSOPDS_SCAN_SHED_MIN", "GOSOPDS_SCAN_SHED_HOUR",
		"GOSOPDS_SCAN_SHED_DAY", "GOSOPDS_SCAN_SHED_DOW", "GOSOPDS_SCAN_START_DIRECTLY",
	} {
		d, ok := settings.DefByKey(k)
		if !ok || !d.Restart {
			t.Fatalf("key %s: found=%v restart=%v", k, ok, d.Restart)
		}
	}
	err := st.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("settings"))
		if err != nil {
			return err
		}
		vals := map[string]string{
			"GOSOPDS_SCAN_SCHEDULED":      "true",
			"GOSOPDS_SCAN_SHED_MIN":       "*/7",
			"GOSOPDS_SCAN_SHED_HOUR":      "4",
			"GOSOPDS_SCAN_SHED_DAY":       "1",
			"GOSOPDS_SCAN_SHED_DOW":       "mon",
			"GOSOPDS_SCAN_START_DIRECTLY": "true",
		}
		for k, v := range vals {
			if err := b.Put([]byte(k), []byte(v)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	ApplyConfigOverrides(&cfg, st)
	if cfg.ScanShedMin != "*/7" || cfg.ScanShedHour != "4" || cfg.ScanShedDay != "1" || cfg.ScanShedDow != "mon" || !cfg.ScanStartDirectly || !cfg.ScanScheduled {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestValidateSettingValueMinimums(t *testing.T) {
	cases := []struct {
		key string
		val string
		ok  bool
	}{
		{"GOSOPDS_SCAN_WATCH_INTERVAL", "1", false},
		{"GOSOPDS_SCAN_WATCH_INTERVAL", "4", false},
		{"GOSOPDS_SCAN_WATCH_INTERVAL", "5", true},
		{"GOSOPDS_SCAN_WATCH_INTERVAL", "60", true},
		{"GOSOPDS_COVER_CACHE_MB", "0", false},
		{"GOSOPDS_COVER_CACHE_MB", "-1", false},
		{"GOSOPDS_COVER_CACHE_MB", "512", true},
		{"GOSOPDS_COVER_EXTRACT_CONCURRENCY", "0", false},
		{"GOSOPDS_COVER_EXTRACT_CONCURRENCY", "3", true},
		{"GOSOPDS_MAXITEMS", "0", false},
		{"GOSOPDS_MAXITEMS", "-5", false},
		{"GOSOPDS_MAXITEMS", "60", true},
		{"GOSOPDS_SPLITITEMS", "0", false},
		{"GOSOPDS_SPLITITEMS", "300", true},
		{"GOSOPDS_SCAN_WORKERS", "0", true},
		{"GOSOPDS_SCAN_WORKERS", "4", true},
	}
	for _, c := range cases {
		d := settings.Def{Key: c.key, Type: "int"}
		_, err := settings.Validate(d, c.val)
		if c.ok && err != nil {
			t.Fatalf("%s=%s: unexpected error %v", c.key, c.val, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%s=%s: expected error", c.key, c.val)
		}
	}
	_, srv := seedStore(t)
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_SCAN_WATCH_INTERVAL", "value": "1"}); w.Code != http.StatusBadRequest {
		t.Fatalf("watch interval api code = %d: %s", w.Code, w.Body.String())
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_MAXITEMS", "value": "0"}); w.Code != http.StatusBadRequest {
		t.Fatalf("maxitems api code = %d: %s", w.Code, w.Body.String())
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_SCAN_WATCH_INTERVAL", "value": "5"}); w.Code != http.StatusOK {
		t.Fatalf("watch interval ok code = %d: %s", w.Code, w.Body.String())
	}
}

func TestAdminBooksPagination(t *testing.T) {
	_, srv := seedStore(t)
	var resp adminBooksResp
	seen := map[uint64]bool{}
	unavail := 0
	for p := 1; p <= 3; p++ {
		decode(t, doGetAdmin(t, srv, fmt.Sprintf("/api/admin/books?searchtype=all&page=%d&limit=3", p)), &resp)
		if resp.Total != 7 || resp.Pages != 3 {
			t.Fatalf("page %d: total=%d pages=%d", p, resp.Total, resp.Pages)
		}
		if p == 3 && len(resp.Items) != 1 {
			t.Fatalf("page 3 items = %d", len(resp.Items))
		}
		if p < 3 && len(resp.Items) != 3 {
			t.Fatalf("page %d items = %d", p, len(resp.Items))
		}
		for _, it := range resp.Items {
			seen[it.UID] = true
			if it.Avail == 0 {
				unavail++
				if it.UID != 4 {
					t.Fatalf("unexpected unavailable uid %d", it.UID)
				}
			}
		}
	}
	if len(seen) != 7 || unavail != 1 {
		t.Fatalf("seen=%d unavail=%d", len(seen), unavail)
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=a&searchterms=Толстой+Л"), &resp)
	if resp.Total != 3 || len(resp.Items) != 3 {
		t.Fatalf("author: total=%d items=%d", resp.Total, len(resp.Items))
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=g&searchterms=classic"), &resp)
	if resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("genre: total=%d items=%d", resp.Total, len(resp.Items))
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=s&searchterms=Мир+Тьмы"), &resp)
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("series: total=%d items=%d", resp.Total, len(resp.Items))
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=m&searchterms=война&limit=1&page=2"), &resp)
	if resp.Total != 2 || resp.Page != 2 || len(resp.Items) != 1 {
		t.Fatalf("m page 2: total=%d page=%d items=%d", resp.Total, resp.Page, len(resp.Items))
	}
	decode(t, doGetAdmin(t, srv, "/api/admin/books?searchtype=b&searchterms=война&limit=10"), &resp)
	if resp.Total != 2 {
		t.Fatalf("b: total=%d", resp.Total)
	}
}

func TestAdminAnnotationClearSticky(t *testing.T) {
	_, srv := seedStore(t)
	var resp bookResponse
	decode(t, doGet(t, srv, "/api/book/7"), &resp)
	if resp.Book.Annotation == "" {
		t.Fatal("lazy extraction did not fill annotation")
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/7", map[string]any{"annotation": ""}); w.Code != http.StatusOK {
		t.Fatalf("clear code = %d: %s", w.Code, w.Body.String())
	}
	decode(t, doGet(t, srv, "/api/book/7"), &resp)
	if resp.Book.Annotation != "" {
		t.Fatalf("cleared annotation restored: %q", resp.Book.Annotation)
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/book/7", map[string]any{"annotation": "Новая"}); w.Code != http.StatusOK {
		t.Fatalf("set code = %d: %s", w.Code, w.Body.String())
	}
	decode(t, doGet(t, srv, "/api/book/7"), &resp)
	if resp.Book.Annotation != "Новая" {
		t.Fatalf("admin annotation = %q", resp.Book.Annotation)
	}
}
