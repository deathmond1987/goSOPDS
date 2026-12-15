package serve

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gosopds/internal/auth"
	"gosopds/internal/booktracker"
	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/opds"
	"gosopds/internal/scan"
	"gosopds/internal/settings"
	"gosopds/internal/store"
	"gosopds/internal/testcorpus"
	"gosopds/internal/torrent"
	"gosopds/internal/web"
)

type fullServer struct {
	t       *testing.T
	st      *store.Store
	cfg     config.Config
	rootLib string
	Handler http.Handler
	Man     *testcorpus.Manifest
}

func newFullServer(t *testing.T) *fullServer {
	t.Helper()
	tmp := t.TempDir()
	rootLib := filepath.Join(tmp, "lib")
	man, err := testcorpus.Generate(rootLib, testcorpus.Corpus())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dataDir, "sopds.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Config{
		DataDir:        dataDir,
		RootLib:        rootLib,
		TempDir:        filepath.Join(tmp, "temp"),
		BookExtensions: ".pdf .djvu .fb2 .epub",
		ScanWorkers:    2,
		InpxEnable:     true,
		ZipScan:        true,
		CoverThumbSize: 300,
		CoverQuality:   75,
		AdminUser:      "admin",
		AdminPass:      "secret123",
		TelebotAPIBase: "http://127.0.0.1:1",
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := scan.New(st, cfg, log).Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.EnsureUser(st, "admin", "secret123", true); err != nil {
		t.Fatal(err)
	}
	cv := covers.NewCache(st, cfg)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz(st))
	opdsSrv := opds.NewServer(st, cv, cfg)
	opdsSrv.Register(mux)
	webSrv := web.NewServer(st, cv, cfg)
	webSrv.SetTorrentEngine(torrent.NewEngine(st, cfg, log))
	webSrv.SetBooktrackerWatcher(booktracker.NewWatcher(st, log))
	webSrv.Register(mux)
	return &fullServer{t: t, st: st, cfg: cfg, rootLib: rootLib, Handler: opdsSrv.Handler(mux), Man: man}
}

func (fs *fullServer) do(method, path string, body io.Reader, cookie string) *httptest.ResponseRecorder {
	fs.t.Helper()
	req := httptest.NewRequest(method, path, body)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	fs.Handler.ServeHTTP(w, req)
	return w
}

func (fs *fullServer) get(path string) *httptest.ResponseRecorder {
	fs.t.Helper()
	return fs.do(http.MethodGet, path, nil, "")
}

func (fs *fullServer) getAs(path, cookie string) *httptest.ResponseRecorder {
	fs.t.Helper()
	return fs.do(http.MethodGet, path, nil, cookie)
}

func (fs *fullServer) doBasic(method, path string, body io.Reader) *httptest.ResponseRecorder {
	fs.t.Helper()
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("admin:secret123")))
	w := httptest.NewRecorder()
	fs.Handler.ServeHTTP(w, req)
	return w
}

func (fs *fullServer) decode(w *httptest.ResponseRecorder, v any) {
	fs.t.Helper()
	if w.Code != http.StatusOK {
		fs.t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		fs.t.Fatalf("json: %v\n%s", err, w.Body.String())
	}
}

func (fs *fullServer) login(user, pass string) string {
	fs.t.Helper()
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	w := fs.do(http.MethodPost, "/api/login", bytes.NewReader(body), "")
	if w.Code != http.StatusOK {
		fs.t.Fatalf("login: code = %d, body: %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		return c.Name + "=" + c.Value
	}
	fs.t.Fatal("login: no cookie")
	return ""
}

func (fs *fullServer) uidOf(title string) uint64 {
	fs.t.Helper()
	var resp struct {
		Items []struct {
			UID   uint64 `json:"uid"`
			Title string `json:"title"`
		} `json:"items"`
	}
	fs.decode(fs.get("/api/books?searchtype=m&searchterms="+url.QueryEscape(title)+"&limit=50"), &resp)
	for _, it := range resp.Items {
		if it.Title == title {
			return it.UID
		}
	}
	fs.t.Fatalf("book %q not found in %d items", title, len(resp.Items))
	return 0
}

func (fs *fullServer) putSetting(key, value string, cookie string) *httptest.ResponseRecorder {
	fs.t.Helper()
	body, _ := json.Marshal(map[string]string{"key": key, "value": value})
	return fs.do(http.MethodPut, "/api/admin/settings", bytes.NewReader(body), cookie)
}

type bookItemJSON struct {
	UID        uint64 `json:"uid"`
	Title      string `json:"title"`
	Authors    []string
	Genres     []struct{} `json:"genres"`
	Links      map[string]string
	Ext        string `json:"ext"`
	Filename   string `json:"filename"`
	Avail      int    `json:"avail"`
	Catalog    string `json:"catalog"`
	Annotation string `json:"annotation"`
	OnShelf    bool   `json:"on_shelf"`
}

type booksJSON struct {
	Total int            `json:"total"`
	Pages int            `json:"pages"`
	Page  int            `json:"page"`
	Limit int            `json:"limit"`
	Items []bookItemJSON `json:"items"`
}

func TestFullServerHealthz(t *testing.T) {
	fs := newFullServer(t)
	w := fs.get("/healthz")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ok") {
		t.Errorf("body = %q", w.Body.String())
	}
}

func TestFullServerCorpusScanned(t *testing.T) {
	fs := newFullServer(t)
	var info struct {
		Title string `json:"title"`
		Auth  bool   `json:"auth"`
		Stats struct {
			Books    int64 `json:"books"`
			Authors  int64 `json:"authors"`
			Genres   int64 `json:"genres"`
			Series   int64 `json:"series"`
			Catalogs int64 `json:"catalogs"`
		} `json:"stats"`
		RandomBook *struct {
			UID   uint64 `json:"uid"`
			Title string `json:"title"`
		} `json:"random_book"`
	}
	fs.decode(fs.get("/api/info"), &info)
	if info.Stats.Books < 5 {
		t.Fatalf("books = %d, want >= 5", info.Stats.Books)
	}
	if info.RandomBook == nil || info.RandomBook.UID == 0 {
		t.Error("random_book missing")
	}
	if info.Title == "" {
		t.Error("title empty")
	}
	if info.Stats.Authors < 4 {
		t.Errorf("authors = %d, want >= 4", info.Stats.Authors)
	}
	if info.Stats.Catalogs < 3 {
		t.Errorf("catalogs = %d, want >= 3", info.Stats.Catalogs)
	}
}

func TestFullServerBooksAPI(t *testing.T) {
	fs := newFullServer(t)
	var resp booksJSON
	fs.decode(fs.get("/api/books?limit=100"), &resp)
	if resp.Total < 5 {
		t.Fatalf("total = %d", resp.Total)
	}
	if len(resp.Items) == 0 {
		t.Fatal("no items")
	}
	for _, it := range resp.Items {
		if it.Genres == nil {
			t.Errorf("book %d: genres is null", it.UID)
		}
		if it.Links["viewhtml"] == "" {
			t.Errorf("book %d: no viewhtml link", it.UID)
		}
	}
	var one booksJSON
	fs.decode(fs.get("/api/books?searchtype=m&searchterms=%D0%9C%D0%B0%D1%81%D1%82%D0%B5%D1%80&limit=10"), &one)
	if one.Total != 1 {
		t.Fatalf("search total = %d, want 1", one.Total)
	}
	if one.Items[0].Title != "Мастер и Маргарита" {
		t.Errorf("title = %q", one.Items[0].Title)
	}
}

func TestFullServerBookDetail(t *testing.T) {
	fs := newFullServer(t)
	uid := fs.uidOf("Мастер и Маргарита")
	var resp struct {
		Book        bookItemJSON `json:"book"`
		Breadcrumbs []struct {
			Name string `json:"name"`
		} `json:"breadcrumbs"`
	}
	fs.decode(fs.get(fmt.Sprintf("/api/book/%d", uid)), &resp)
	if resp.Book.Title != "Мастер и Маргарита" {
		t.Errorf("title = %q", resp.Book.Title)
	}
	if len(resp.Breadcrumbs) == 0 {
		t.Error("breadcrumbs empty")
	}
	if resp.Book.Annotation == "" {
		t.Error("annotation empty")
	}
	w := fs.get("/api/book/999999")
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown uid: code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("unknown uid content-type = %q", ct)
	}
}

func TestFullServerDownload(t *testing.T) {
	fs := newFullServer(t)
	uid := fs.uidOf("Мастер и Маргарита")
	w := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/download/%d/0", uid), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("download0: code = %d", w.Code)
	}
	cd := w.Header().Get("Content-Disposition")
	if !strings.Contains(cd, "attachment") {
		t.Errorf("content-disposition = %q", cd)
	}
	if !strings.Contains(cd, ".fb2") {
		t.Errorf("content-disposition has no ext: %q", cd)
	}
	if w.Body.Len() == 0 {
		t.Error("empty body")
	}
	zw := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/download/%d/1", uid), nil)
	if zw.Code != http.StatusOK {
		t.Fatalf("download1: code = %d", zw.Code)
	}
	if !bytes.HasPrefix(zw.Body.Bytes(), []byte("PK\x03\x04")) {
		t.Error("download1 is not a zip")
	}
	if miss := fs.doBasic(http.MethodGet, "/opds/v2/download/999999/0", nil); miss.Code != http.StatusNotFound {
		t.Errorf("unknown uid download: code = %d", miss.Code)
	}
	if bad := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/download/%d/2", uid), nil); bad.Code != http.StatusNotFound {
		t.Errorf("bad flag: code = %d", bad.Code)
	}
}

func TestFullServerConvert(t *testing.T) {
	fs := newFullServer(t)
	uid := fs.uidOf("Мастер и Маргарита")
	if w := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/convert/%d/pdf", uid), nil); w.Code != http.StatusNotFound {
		t.Errorf("convert bad ctype: code = %d, want 404", w.Code)
	}
	if w := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/convert/%d/mobi", uid), nil); w.Code != http.StatusNotFound {
		t.Errorf("convert mobi: code = %d, want 404", w.Code)
	}
	if w := fs.doBasic(http.MethodGet, "/opds/v2/convert/999999/epub", nil); w.Code != http.StatusNotFound {
		t.Errorf("convert unknown uid: code = %d, want 404", w.Code)
	}
	w := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/convert/%d/epub", uid), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("convert epub: code = %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "epub") {
		t.Errorf("content-type = %q", w.Header().Get("Content-Type"))
	}
	if !bytes.HasPrefix(w.Body.Bytes(), []byte("PK\x03\x04")) {
		t.Error("epub output is not a zip container")
	}
	e3 := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/convert/%d/epub3", uid), nil)
	if e3.Code != http.StatusOK {
		t.Fatalf("convert epub3: code = %d, body: %s", e3.Code, e3.Body.String())
	}
	if ct := e3.Header().Get("Content-Type"); !strings.Contains(ct, "epub") {
		t.Errorf("epub3 content-type = %q", ct)
	}
	if !bytes.HasPrefix(e3.Body.Bytes(), []byte("PK\x03\x04")) {
		t.Error("epub3 output is not a zip container")
	}
	if cd := e3.Header().Get("Content-Disposition"); !strings.Contains(cd, ".epub3") {
		t.Errorf("epub3 content-disposition = %q", cd)
	}
	kfx := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/convert/%d/kfx", uid), nil)
	if kfx.Code != http.StatusOK {
		t.Fatalf("convert kfx: code = %d, body: %s", kfx.Code, kfx.Body.String())
	}
	if ct := kfx.Header().Get("Content-Type"); !strings.Contains(ct, "kfx") {
		t.Errorf("kfx content-type = %q", ct)
	}
	if kfx.Body.Len() == 0 {
		t.Error("kfx output is empty")
	}
	if cd := kfx.Header().Get("Content-Disposition"); !strings.Contains(cd, ".kfx") {
		t.Errorf("kfx content-disposition = %q", cd)
	}
}

func TestFullServerOPDSFeeds(t *testing.T) {
	fs := newFullServer(t)
	for _, path := range []string{
		"/opds", "/opds/v2/", "/.well-known/opds",
		"/opds/v2/catalogs", "/opds/v2/genres",
		"/opds/v2/books", "/opds/v2/authors", "/opds/v2/series",
		"/opds/v2/search/books",
	} {
		w := fs.doBasic(http.MethodGet, path, nil)
		if w.Code != http.StatusOK && w.Code != http.StatusMovedPermanently && w.Code != http.StatusFound {
			t.Errorf("%s: code = %d, body: %s", path, w.Code, w.Body.String())
		}
	}
	w := fs.doBasic(http.MethodGet, "/opds/v2/search/books/m/"+url.QueryEscape("Мастер"), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("search: code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "atom") {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.Contains(w.Body.String(), "Мастер") {
		t.Error("search feed has no book title")
	}
	if w := fs.doBasic(http.MethodGet, "/opds/v2/search/books/zz/x", nil); w.Code != http.StatusNotFound {
		t.Errorf("bad search type: code = %d", w.Code)
	}
}

func TestFullServerBooktracker(t *testing.T) {
	fs := newFullServer(t)
	if w := fs.get("/api/admin/booktracker"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anon booktracker: code = %d, want 401", w.Code)
	}
	cookie := fs.login("admin", "secret123")
	var st struct {
		Enabled   bool   `json:"enabled"`
		URL       string `json:"url"`
		MagnetSet bool   `json:"magnet_set"`
		Default   string `json:"default_url"`
	}
	if w := fs.getAs("/api/admin/booktracker", cookie); w.Code != http.StatusOK {
		t.Fatalf("booktracker status: code = %d", w.Code)
	} else {
		fs.decode(w, &st)
		if !st.Enabled || st.URL == "" || st.MagnetSet || !strings.Contains(st.Default, "booktracker.org") {
			t.Errorf("booktracker status = %+v", st)
		}
	}
	if w := fs.putSetting("GOSOPDS_BOOKTRACKER_INTERVAL", "30", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("interval < 60: code = %d, want 400", w.Code)
	}
	if w := fs.putSetting("GOSOPDS_BOOKTRACKER_URL", "не-url", cookie); w.Code != http.StatusOK {
		t.Fatalf("bad url save: code = %d", w.Code)
	}
	var check struct {
		OK     bool `json:"ok"`
		Status struct {
			LastError string `json:"last_error"`
		} `json:"status"`
	}
	w := fs.do(http.MethodPost, "/api/admin/booktracker/check", nil, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("check: code = %d, body: %s", w.Code, w.Body.String())
	}
	fs.decode(w, &check)
	if check.OK || !strings.Contains(check.Status.LastError, "id темы") {
		t.Errorf("check result = %+v", check)
	}
	var apply struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	w = fs.do(http.MethodPost, "/api/admin/booktracker/apply", nil, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("apply: code = %d, body: %s", w.Code, w.Body.String())
	}
	fs.decode(w, &apply)
	if apply.OK || !strings.Contains(apply.Error, "нет обновления") {
		t.Errorf("apply result = %+v", apply)
	}
	if w := fs.do(http.MethodPost, "/api/admin/booktracker/bogus", nil, cookie); w.Code != http.StatusNotFound {
		t.Errorf("bogus endpoint: code = %d, want 404", w.Code)
	}
}

func TestFullServerAdminFlow(t *testing.T) {
	fs := newFullServer(t)
	if w := fs.get("/api/admin/settings"); w.Code != http.StatusUnauthorized {
		t.Fatalf("anon admin: code = %d, want 401", w.Code)
	}
	cookie := fs.login("admin", "secret123")
	if w := fs.getAs("/api/session", cookie); w.Code != http.StatusOK {
		t.Fatalf("session: %d", w.Code)
	}
	var list struct {
		Items []struct {
			Key     string `json:"key"`
			Value   string `json:"value"`
			Default string `json:"default"`
			Type    string `json:"type"`
			Restart bool   `json:"restart"`
		} `json:"items"`
	}
	fs.decode(fs.getAs("/api/admin/settings", cookie), &list)
	wantRestart := 0
	for _, d := range settings.Registry {
		if d.Restart {
			wantRestart++
		}
	}
	if len(list.Items) != len(settings.Registry) {
		t.Fatalf("settings = %d, want %d", len(list.Items), len(settings.Registry))
	}
	restart := 0
	seen := map[string]bool{}
	for _, it := range list.Items {
		seen[it.Key] = true
		if it.Restart {
			restart++
		}
	}
	if restart != wantRestart {
		t.Errorf("restart settings = %d, want %d", restart, wantRestart)
	}
	for _, key := range []string{"GOSOPDS_TITLE", "GOSOPDS_AUTH", "GOSOPDS_SCAN_WATCH_INTERVAL", "GOSOPDS_PROXY", "GOSOPDS_TELEBOT_ENABLE", "GOSOPDS_TELEBOT_API_TOKEN", "GOSOPDS_TELEBOT_BOOKSPERPAGE", "GOSOPDS_TORRENT_MAGNET", "GOSOPDS_TORRENT_TORRENT", "GOSOPDS_TORRENT_PRUNE", "GOSOPDS_TORRENT_DIR", "GOSOPDS_BOOKTRACKER_ENABLE", "GOSOPDS_BOOKTRACKER_URL", "GOSOPDS_BOOKTRACKER_INTERVAL", "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "GOSOPDS_BOOKTRACKER_NOTIFY"} {
		if !seen[key] {
			t.Errorf("setting %s missing", key)
		}
	}
	if w := fs.putSetting("GOSOPDS_UNKNOWN", "x", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("unknown key: code = %d", w.Code)
	}
	if w := fs.putSetting("GOSOPDS_COVER_QUALITY", "500", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("bad int: code = %d", w.Code)
	}
	if w := fs.putSetting("GOSOPDS_AUTH", "maybe", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("bad bool: code = %d", w.Code)
	}
	if w := fs.get("/api/admin/torrent"); w.Code != http.StatusUnauthorized {
		t.Errorf("anon torrent status: code = %d, want 401", w.Code)
	}
	var ts struct {
		Prune bool `json:"prune"`
		State struct {
			Status string `json:"status"`
		} `json:"state"`
	}
	if w := fs.getAs("/api/admin/torrent", cookie); w.Code != http.StatusOK {
		t.Errorf("torrent status: code = %d", w.Code)
	} else {
		fs.decode(w, &ts)
		if !ts.Prune || ts.State.Status != "" {
			t.Errorf("torrent status = %+v", ts)
		}
	}
	if w := fs.do(http.MethodPost, "/api/admin/torrent/sync", nil, cookie); w.Code != http.StatusAccepted {
		t.Errorf("sync without magnet: code = %d, want 202", w.Code)
	}
	if w := fs.do(http.MethodPost, "/api/admin/torrent/stop", nil, cookie); w.Code != http.StatusOK {
		t.Errorf("stop: code = %d", w.Code)
	}
	if w := fs.get("/api/admin/telegram/test"); w.Code != http.StatusUnauthorized {
		t.Errorf("anon telegram test: code = %d, want 401", w.Code)
	}
	if w := fs.do(http.MethodGet, "/api/admin/telegram/test", nil, cookie); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("telegram test GET: code = %d, want 405", w.Code)
	}
	if w := fs.do(http.MethodPost, "/api/admin/telegram/test", nil, cookie); w.Code != http.StatusOK {
		t.Errorf("telegram test: code = %d", w.Code)
	}
	if w := fs.putSetting("GOSOPDS_TITLE", "Моя библиотека", cookie); w.Code != http.StatusOK {
		t.Errorf("valid save: code = %d", w.Code)
	}
	var after struct {
		Items []struct {
			Key      string `json:"key"`
			Value    string `json:"value"`
			Modified bool   `json:"modified"`
		} `json:"items"`
	}
	fs.decode(fs.getAs("/api/admin/settings", cookie), &after)
	for _, it := range after.Items {
		if it.Key == "GOSOPDS_TITLE" {
			if it.Value != "Моя библиотека" || !it.Modified {
				t.Errorf("title not saved: %+v", it)
			}
		}
	}
	dreq := fs.do(http.MethodDelete, "/api/admin/settings?key=GOSOPDS_TITLE", nil, cookie)
	if dreq.Code != http.StatusOK {
		t.Errorf("reset: code = %d", dreq.Code)
	}
}

func TestFullServerMethodMatrix(t *testing.T) {
	fs := newFullServer(t)
	cases := []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/api/books", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/info", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/login", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/logout", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/books", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/nope", http.StatusNotFound},
		{http.MethodGet, "/api/admin/nope", http.StatusNotFound},
		{http.MethodPost, "/api/book/1", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/facets", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/session", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/authors", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		w := fs.do(c.method, c.path, nil, "")
		if w.Code != c.want {
			t.Errorf("%s %s: code = %d, want %d", c.method, c.path, w.Code, c.want)
		}
	}
}

func TestFullServerShelvesFlow(t *testing.T) {
	fs := newFullServer(t)
	uid := fs.uidOf("Марс")
	var guest struct {
		Authenticated bool `json:"authenticated"`
	}
	fs.decode(fs.get("/api/session"), &guest)
	if guest.Authenticated {
		t.Error("guest is authenticated")
	}
	cookie := fs.login("admin", "secret123")
	addBody, _ := json.Marshal(map[string]uint64{"uid": uid})
	add := fs.do(http.MethodPost, "/api/shelves", bytes.NewReader(addBody), cookie)
	if add.Code != http.StatusOK {
		t.Fatalf("shelf add: %d %s", add.Code, add.Body.String())
	}
	var shelf struct {
		Items []struct {
			UID uint64 `json:"uid"`
		} `json:"items"`
	}
	fs.decode(fs.getAs("/api/shelves", cookie), &shelf)
	found := false
	for _, it := range shelf.Items {
		if it.UID == uid {
			found = true
		}
	}
	if !found {
		t.Errorf("book %d not on shelf: %+v", uid, shelf)
	}
	del := fs.do(http.MethodDelete, "/api/shelves/"+fmt.Sprint(uid), nil, cookie)
	if del.Code != http.StatusOK {
		t.Errorf("shelf delete: %d %s", del.Code, del.Body.String())
	}
}

func TestFullServerThumbAndCover(t *testing.T) {
	fs := newFullServer(t)
	uid := fs.uidOf("Мастер и Маргарита")
	w := fs.get(fmt.Sprintf("/thumb/%d", uid))
	if w.Code != http.StatusOK {
		t.Fatalf("thumb: code = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("thumb content-type = %q", ct)
	}
	if w.Body.Len() == 0 {
		t.Error("thumb body empty")
	}
	if cc := w.Header().Get("Cache-Control"); cc == "" {
		t.Error("thumb has no cache-control")
	}
	c := fs.get(fmt.Sprintf("/cover/%d", uid))
	if c.Code != http.StatusOK {
		t.Fatalf("cover: code = %d", c.Code)
	}
	if c.Body.Len() == 0 {
		t.Error("cover body empty")
	}
	if miss := fs.get("/thumb/999999"); miss.Code != http.StatusNotFound {
		t.Errorf("unknown thumb: code = %d", miss.Code)
	}
	if miss := fs.get("/cover/999999"); miss.Code != http.StatusNotFound {
		t.Errorf("unknown cover: code = %d", miss.Code)
	}
	authed := fs.doBasic(http.MethodGet, fmt.Sprintf("/opds/v2/thumb/%d", uid), nil)
	if authed.Code != http.StatusOK {
		t.Errorf("opds thumb: code = %d", authed.Code)
	}
	noCover := fs.uidOf("Марс")
	plain := fs.get(fmt.Sprintf("/thumb/%d", noCover))
	if plain.Code != http.StatusOK {
		t.Errorf("thumb without cover: code = %d", plain.Code)
	}
	if cc := plain.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("nocover cache-control = %q", cc)
	}
}

func TestFullServerBooksParams(t *testing.T) {
	fs := newFullServer(t)
	cases := []struct {
		query     string
		wantLimit int
		wantPage  int
	}{
		{"limit=0", 60, 1},
		{"", 60, 1},
		{"limit=99999", 300, 1},
		{"limit=-5", 60, 1},
		{"limit=abc", 60, 1},
		{"page=0", 60, 1},
		{"page=-3", 60, 1},
		{"page=abc", 60, 1},
		{"page=2&limit=2", 2, 2},
	}
	for _, c := range cases {
		var resp booksJSON
		fs.decode(fs.get("/api/books?"+c.query), &resp)
		if resp.Limit != c.wantLimit {
			t.Errorf("%q: limit = %d, want %d", c.query, resp.Limit, c.wantLimit)
		}
		if resp.Page != c.wantPage {
			t.Errorf("%q: page = %d, want %d", c.query, resp.Page, c.wantPage)
		}
	}
	var over booksJSON
	fs.decode(fs.get("/api/books?page=9999&limit=2"), &over)
	if over.Page != over.Pages {
		t.Errorf("page beyond last: page = %d, pages = %d", over.Page, over.Pages)
	}
	if len(over.Items) == 0 {
		t.Error("page beyond last: no items on clamped page")
	}
}

func TestFullServerBooksSearchTypes(t *testing.T) {
	fs := newFullServer(t)
	uid := fmt.Sprint(fs.uidOf("Марс"))
	for _, typ := range []string{"m", "b", "a", "s", "g"} {
		var resp booksJSON
		fs.decode(fs.get("/api/books?searchtype="+typ+"&searchterms=x&limit=5"), &resp)
	}
	for _, typ := range []string{"d", "i"} {
		var resp booksJSON
		fs.decode(fs.get("/api/books?searchtype="+typ+"&searchterms="+uid+"&limit=5"), &resp)
	}
	if w := fs.get("/api/books?searchtype=d&searchterms=abc"); w.Code != http.StatusBadRequest {
		t.Errorf("bad id for d: code = %d, want 400", w.Code)
	}
	if w := fs.get("/api/books?searchtype=zz"); w.Code != http.StatusBadRequest {
		t.Errorf("bad searchtype: code = %d, want 400", w.Code)
	}
	if w := fs.get("/api/books?searchtype=u&limit=5"); w.Code != http.StatusUnauthorized {
		t.Errorf("anon shelf: code = %d, want 401", w.Code)
	}
	cookie := fs.login("admin", "secret123")
	addBody, _ := json.Marshal(map[string]uint64{"uid": fs.uidOf("Марс")})
	if w := fs.do(http.MethodPost, "/api/shelves", bytes.NewReader(addBody), cookie); w.Code != http.StatusOK {
		t.Fatalf("shelf add: %d", w.Code)
	}
	var shelf booksJSON
	fs.decode(fs.getAs("/api/books?searchtype=u&limit=5", cookie), &shelf)
	if len(shelf.Items) != 1 || shelf.Items[0].UID != fs.uidOf("Марс") {
		t.Errorf("shelf list: %+v", shelf.Items)
	}
	if !shelf.Items[0].OnShelf {
		t.Error("on_shelf flag missing")
	}
}
