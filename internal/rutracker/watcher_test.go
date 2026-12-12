package rutracker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type fakeRutracker struct {
	mu            sync.Mutex
	password      string
	cookie        string
	body          string
	status        int
	torrentStatus int
	logins        int
	topicReqs     int
}

var torrentFixture = []byte("d8:announce33:http://tracker.example.org4:infod4:name9:TestPack12:piece lengthe")

func (f *fakeRutracker) Handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/forum/login.php", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.logins++
		pass := f.password
		f.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		if r.Form.Get("username") == "user" && r.Form.Get("password") == pass {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: f.cookie, Path: "/"})
			http.Redirect(w, r, "/forum/index.php", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/forum/login.php?logged_out=true", http.StatusFound)
	})
	mux.HandleFunc("/forum/viewtopic.php", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.topicReqs++
		body, status := f.body, f.status
		f.mu.Unlock()
		ck, err := r.Cookie(cookieName)
		if err != nil || ck.Value != f.expectedCookie() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	})
	dlHandler := func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		status := f.torrentStatus
		f.mu.Unlock()
		ck, err := r.Cookie(cookieName)
		if err != nil || ck.Value != f.expectedCookie() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if status != 0 {
			http.Error(w, "boom", status)
			return
		}
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(torrentFixture)
	}
	mux.HandleFunc("/forum/dl.php", dlHandler)
	mux.HandleFunc("/dl.php", dlHandler)
	return mux
}

func (f *fakeRutracker) expectedCookie() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cookie
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "rt.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func setSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
	err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatalf("set setting %s: %v", key, err)
	}
}

func getSetting(t *testing.T, st *store.Store, key string) string {
	t.Helper()
	var val string
	_ = st.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket([]byte("settings")).Get([]byte(key)); v != nil {
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				val = rec.Value
			}
		}
		return nil
	})
	return val
}

func magnetFor(hash string) string {
	return "magnet:?xt=urn:btih:" + hash + "&dn=TestTorrent&tr=udp%3A%2F%2Ftracker.example"
}

func topicHTML(hash string) string {
	return `<html><body><div class="content"><a href="` + magnetFor(hash) + `">magnet</a></div></body></html>`
}

func topicHTMLWithTorrent(hash string) string {
	return topicHTML(hash) + `<a href="../../dl.php?t=5462398">Скачать торрент</a>`
}

func TestWatcherTorrentFileApply(t *testing.T) {
	st := newTestStore(t)
	dataDir := t.TempDir()
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTMLWithTorrent(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, applied := newWatcher(t, st, dataDir)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(*applied) != 1 {
		t.Fatalf("applied = %v", *applied)
	}
	wantPath := filepath.Join(dataDir, "rutracker", "5462398-"+hashA+".torrent")
	if got := getSetting(t, st, "GOSOPDS_TORRENT_TORRENT"); got != wantPath {
		t.Errorf("torrent path setting = %q, want %q", got, wantPath)
	}
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("torrent file not written: %v", err)
	}
	if !bytes.Equal(data, torrentFixture) {
		t.Errorf("torrent file content mismatch")
	}
	if got := getSetting(t, st, magnetKey); got != magnetFor(hashA) {
		t.Errorf("magnet = %q", got)
	}
	status := w.Status()
	if status.TorrentFile != wantPath || status.Warning != "" {
		t.Errorf("status = %+v", status)
	}
}

func TestWatcherTorrentFallbackToMagnet(t *testing.T) {
	st := newTestStore(t)
	dataDir := t.TempDir()
	// в теме нет ссылки на .torrent — применяем только магнит
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, _ := newWatcher(t, st, dataDir)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if got := getSetting(t, st, magnetKey); got != magnetFor(hashA) {
		t.Errorf("magnet = %q", got)
	}
	if got := getSetting(t, st, "GOSOPDS_TORRENT_TORRENT"); got != "" {
		t.Errorf("torrent path must stay empty, got %q", got)
	}
	if w.Status().TorrentFile != "" {
		t.Error("status torrent_file must be empty")
	}
}

func TestWatcherTorrentDownloadFails(t *testing.T) {
	st := newTestStore(t)
	dataDir := t.TempDir()
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTMLWithTorrent(hashA), status: 200, torrentStatus: 500}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, applied := newWatcher(t, st, dataDir)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check must fall back to magnet without error, got %v", err)
	}
	if len(*applied) != 1 || getSetting(t, st, magnetKey) != magnetFor(hashA) {
		t.Error("magnet must still be applied")
	}
	if got := getSetting(t, st, "GOSOPDS_TORRENT_TORRENT"); got != "" {
		t.Errorf("torrent path must stay empty, got %q", got)
	}
	st2 := w.Status()
	if !strings.Contains(st2.Warning, ".torrent") {
		t.Errorf("warning = %q, want .torrent hint", st2.Warning)
	}
}

func TestWatcherTorrentSettingOff(t *testing.T) {
	st := newTestStore(t)
	dataDir := t.TempDir()
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTMLWithTorrent(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")
	setSetting(t, st, "GOSOPDS_RUTRACKER_TORRENT", "false")

	w, _ := newWatcher(t, st, dataDir)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if got := getSetting(t, st, "GOSOPDS_TORRENT_TORRENT"); got != "" {
		t.Errorf("torrent path must stay empty when disabled, got %q", got)
	}
	if w.Status().TorrentFile != "" {
		t.Error("status torrent_file must be empty")
	}
}

func TestLoadSettingsTorrentFlag(t *testing.T) {
	st := newTestStore(t)
	if !LoadSettings(st).TorrentFile {
		t.Error("torrent file must be enabled by default")
	}
	setSetting(t, st, "GOSOPDS_RUTRACKER_TORRENT", "false")
	if LoadSettings(st).TorrentFile {
		t.Error("torrent file must be disabled")
	}
}

func newWatcher(t *testing.T, st *store.Store, dataDir string) (*Watcher, *[]string) {
	t.Helper()
	w := NewWatcher(st, config.Config{DataDir: dataDir}, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	applied := &[]string{}
	w.SetOnApply(func(m string) { *applied = append(*applied, m) })
	return w, applied
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("log: %s", strings.TrimSpace(string(p)))
	return len(p), nil
}

func TestWatcherLoginAndApply(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{password: "secret", cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_USERNAME", "user")
	setSetting(t, st, "GOSOPDS_RUTRACKER_PASSWORD", "secret")

	w, applied := newWatcher(t, st, t.TempDir())
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if f.logins != 1 {
		t.Errorf("expected 1 login, got %d", f.logins)
	}
	if got := getSetting(t, st, magnetKey); got != magnetFor(hashA) {
		t.Errorf("magnet setting = %q, want %q", got, magnetFor(hashA))
	}
	if len(*applied) != 1 || (*applied)[0] != magnetFor(hashA) {
		t.Errorf("onApply calls = %v", *applied)
	}
	status := w.Status()
	if status.CurrentHash != hashA || status.AppliedHash != hashA {
		t.Errorf("status = %+v", status)
	}
	if status.LastError != "" || status.Checks != 1 || status.Updates != 1 {
		t.Errorf("status counters = %+v", status)
	}

	// повторная проверка без изменений — ничего не применяем
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("second check: %v", err)
	}
	if len(*applied) != 1 {
		t.Errorf("second check must not re-apply, applied = %v", *applied)
	}
	if w.Status().Updates != 1 {
		t.Errorf("updates = %d, want 1", w.Status().Updates)
	}

	// раздача обновилась — новый magnet применяется
	f.mu.Lock()
	f.body = topicHTML(hashB)
	f.mu.Unlock()
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("third check: %v", err)
	}
	if got := getSetting(t, st, magnetKey); got != magnetFor(hashB) {
		t.Errorf("magnet after update = %q", got)
	}
	if len(*applied) != 2 {
		t.Errorf("applied = %v, want 2", *applied)
	}
}

func TestWatcherManualCookie(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, _ := newWatcher(t, st, t.TempDir())
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check with manual cookie: %v", err)
	}
	if f.logins != 0 {
		t.Errorf("manual cookie must skip login, got %d logins", f.logins)
	}
	if got := getSetting(t, st, magnetKey); got != magnetFor(hashA) {
		t.Errorf("magnet = %q", got)
	}
}

func TestWatcherNoAuthFails(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")

	w, applied := newWatcher(t, st, t.TempDir())
	err := w.Check(context.Background())
	if err == nil {
		t.Fatal("expected error without cookie/credentials")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("error = %v, want 403 hint", err)
	}
	if len(*applied) != 0 {
		t.Errorf("nothing must be applied: %v", *applied)
	}
	if getSetting(t, st, magnetKey) != "" {
		t.Error("magnet setting must stay empty")
	}
	if w.Status().LastError == "" {
		t.Error("status must contain last error")
	}
}

func TestWatcherBadCredentials(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{password: "secret", cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_USERNAME", "user")
	setSetting(t, st, "GOSOPDS_RUTRACKER_PASSWORD", "wrong")

	w, _ := newWatcher(t, st, t.TempDir())
	err := w.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "вход не выполнен") {
		t.Fatalf("expected login error, got %v", err)
	}
}

func TestWatcherAutoApplyOff(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")
	setSetting(t, st, "GOSOPDS_RUTRACKER_AUTOAPPLY", "false")

	w, applied := newWatcher(t, st, t.TempDir())
	err := w.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "автоприменение выключено") {
		t.Fatalf("expected autoapply-off error, got %v", err)
	}
	if len(*applied) != 0 || getSetting(t, st, magnetKey) != "" {
		t.Error("must not apply when autoapply is off")
	}
}

func TestWatcherNoURL(t *testing.T) {
	st := newTestStore(t)
	w, _ := newWatcher(t, st, t.TempDir())
	if err := w.Check(context.Background()); err == nil {
		t.Fatal("expected error without URL")
	}
}

func TestWatcherNoMagnets(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: "<html>пусто</html>", status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=1")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, _ := newWatcher(t, st, t.TempDir())
	err := w.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "magnet") {
		t.Fatalf("expected no-magnet error, got %v", err)
	}
}

func TestLoadSettingsIntervalClamp(t *testing.T) {
	st := newTestStore(t)
	setSetting(t, st, "GOSOPDS_RUTRACKER_INTERVAL", "10")
	s := LoadSettings(st)
	if s.Interval < 60*1e9 {
		t.Errorf("interval = %v, want >= 60s", s.Interval)
	}
	setSetting(t, st, "GOSOPDS_RUTRACKER_INTERVAL", "900")
	s = LoadSettings(st)
	if s.Interval.Seconds() != 900 {
		t.Errorf("interval = %v, want 900s", s.Interval)
	}
}

func captureNotes(w *Watcher) *[]string {
	notes := &[]string{}
	w.SetNotifier(func(text string) { *notes = append(*notes, text) })
	return notes
}

func noteContains(notes []string, substr string) bool {
	for _, n := range notes {
		if strings.Contains(n, substr) {
			return true
		}
	}
	return false
}

func TestWatcherNotifyReLoginAndUpdate(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{password: "secret", cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_USERNAME", "user")
	setSetting(t, st, "GOSOPDS_RUTRACKER_PASSWORD", "secret")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	all := *notes
	if !noteContains(all, "повторный вход выполнен") {
		t.Errorf("expected relogin notification, got %v", all)
	}
	if !noteContains(all, "обновление раздачи применено") || !noteContains(all, hashA) {
		t.Errorf("expected update notification with hash, got %v", all)
	}
}

func TestWatcherNotifyTorrentApply(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTMLWithTorrent(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	all := *notes
	if !noteContains(all, "скачан .torrent") {
		t.Errorf("expected torrent notification, got %v", all)
	}
}

func TestWatcherNotifyOff(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")
	setSetting(t, st, "GOSOPDS_RUTRACKER_NOTIFY", "false")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(*notes) != 0 {
		t.Errorf("notify off must not send messages, got %v", *notes)
	}
}

func TestWatcherNotifyNoCredentials(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err == nil {
		t.Fatal("expected error without credentials")
	}
	if !noteContains(*notes, "нужен вход, но логин/пароль не заданы") {
		t.Errorf("expected credentials notification, got %v", *notes)
	}
}

func TestWatcherNotifyLoginFails(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{password: "secret", cookie: "SESS", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_USERNAME", "user")
	setSetting(t, st, "GOSOPDS_RUTRACKER_PASSWORD", "wrong")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err == nil {
		t.Fatal("expected login error")
	}
	if !noteContains(*notes, "повторный вход не выполнен") {
		t.Errorf("expected login failure notification, got %v", *notes)
	}
}

func TestWatcherNotifyAutoApplyOff(t *testing.T) {
	st := newTestStore(t)
	f := &fakeRutracker{cookie: "MANUAL", body: topicHTML(hashA), status: 200}
	srv := httptest.NewServer(f.Handler(t))
	defer srv.Close()

	setSetting(t, st, "GOSOPDS_RUTRACKER_URL", srv.URL+"/forum/viewtopic.php?t=5462398")
	setSetting(t, st, "GOSOPDS_RUTRACKER_COOKIE", "MANUAL")
	setSetting(t, st, "GOSOPDS_RUTRACKER_AUTOAPPLY", "false")

	w, _ := newWatcher(t, st, t.TempDir())
	notes := captureNotes(w)
	if err := w.Check(context.Background()); err == nil {
		t.Fatal("expected error when autoapply off")
	}
	if !noteContains(*notes, "автоприменение выключено") {
		t.Errorf("expected autoapply-off notification, got %v", *notes)
	}
}
