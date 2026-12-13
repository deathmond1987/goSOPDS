package booktracker

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const (
	testHashOld = "aabbccddeeff00112233445566778899aabbccdd"
	testHashNew = "11223344556677889900aabbccddeeff00112233"
)

type fakeBooktracker struct {
	mu     sync.Mutex
	body   string
	status int
	reqs   int
}

func (f *fakeBooktracker) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs++
		body, status := f.body, f.status
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		fmt.Fprint(w, body)
	})
}

func topicHTML(hash string) string {
	return `<html><body><a href="magnet:?xt=urn:btih:` + hash +
		`&amp;tr=http%3A%2F%2Fbt.booktracker.work%2Fann%3Fmagnet">Скачать раздачу по magnet-ссылке · 548,32 GB</a></body></html>`
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "bt.db"))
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

func newWatcherWithServer(t *testing.T, fake *fakeBooktracker) (*Watcher, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(fake.Handler())
	t.Cleanup(srv.Close)
	st := newTestStore(t)
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_URL", srv.URL+"/viewtopic.php?t=46979")
	return NewWatcher(st, nil), srv
}

func TestLoadSettingsDefaults(t *testing.T) {
	st := newTestStore(t)
	s := LoadSettings(st)
	if !s.Enabled || s.URL != defaultTopicURL || !s.AutoApply || !s.Notify {
		t.Errorf("defaults = %+v", s)
	}
	if s.Interval != defaultInterval {
		t.Errorf("interval = %v, want %v", s.Interval, defaultInterval)
	}
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_INTERVAL", "10")
	if s := LoadSettings(st); s.Interval != minInterval {
		t.Errorf("interval clamp = %v, want %v", s.Interval, minInterval)
	}
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_INTERVAL", "900")
	if s := LoadSettings(st); s.Interval != 900*1e9 {
		t.Errorf("interval = %v", s.Interval)
	}
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_ENABLE", "false")
	if s := LoadSettings(st); s.Enabled {
		t.Errorf("enable = false expected")
	}
}

func TestLoadSettingsEnvOverride(t *testing.T) {
	st := newTestStore(t)
	t.Setenv("GOSOPDS_BOOKTRACKER_ENABLE", "false")
	if s := LoadSettings(st); s.Enabled {
		t.Errorf("env override: enabled = true, want false")
	}
	t.Setenv("GOSOPDS_BOOKTRACKER_ENABLE", "true")
	if s := LoadSettings(st); !s.Enabled {
		t.Errorf("env override: enabled = false, want true")
	}
	t.Setenv("GOSOPDS_BOOKTRACKER_ENABLE", "")
	if s := LoadSettings(st); !s.Enabled {
		t.Errorf("empty env must not override default true")
	}
}

func TestWatcherNoUpdate(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashOld), status: 0}
	w, _ := newWatcherWithServer(t, fake)
	st := w.st
	setSetting(t, st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	applied := false
	w.SetOnApply(func(string) { applied = true })
	var notified []string
	w.SetNotifier(func(text string) { notified = append(notified, text) })

	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if applied || len(notified) != 0 {
		t.Errorf("applied=%v notified=%v", applied, notified)
	}
	doc := w.Status()
	if doc.CurrentHash != testHashOld || !doc.MagnetSet || doc.LastError != "" {
		t.Errorf("status = %+v", doc)
	}
}

func TestWatcherAppliesUpdate(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	var appliedMagnet string
	w.SetOnApply(func(m string) { appliedMagnet = m })
	var notified []string
	w.SetNotifier(func(text string) { notified = append(notified, text) })

	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	saved := getSetting(t, w.st, magnetKey)
	if !strings.Contains(saved, testHashNew) {
		t.Fatalf("saved magnet = %q", saved)
	}
	if appliedMagnet == "" || !strings.Contains(appliedMagnet, testHashNew) {
		t.Errorf("onApply magnet = %q", appliedMagnet)
	}
	if len(notified) != 1 || !strings.Contains(notified[0], testHashNew) {
		t.Errorf("notified = %v", notified)
	}
	doc := w.Status()
	if doc.AppliedHash != testHashNew || doc.DetectedHash != testHashNew || doc.Updates != 1 || doc.AppliedAt == "" {
		t.Errorf("status = %+v", doc)
	}
	// повторная проверка — уже применено, noop
	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("repeat check: %v", err)
	}
	if doc := w.Status(); doc.Updates != 1 {
		t.Errorf("updates after repeat = %+v", doc)
	}
}

func TestWatcherAutoApplyOff(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	st := w.st
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "false")
	setSetting(t, st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	applied := false
	w.SetOnApply(func(string) { applied = true })
	var notified []string
	w.SetNotifier(func(text string) { notified = append(notified, text) })

	err := w.Check(t.Context())
	if err == nil || !strings.Contains(err.Error(), testHashNew) {
		t.Fatalf("check err = %v", err)
	}
	if applied {
		t.Errorf("onApply called despite autoapply=false")
	}
	if len(notified) != 1 || !strings.Contains(notified[0], testHashNew) {
		t.Errorf("notified = %v", notified)
	}
	if got := getSetting(t, st, magnetKey); !strings.Contains(got, testHashOld) {
		t.Errorf("magnet changed: %q", got)
	}
}

func TestWatcherNotifyOff(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_NOTIFY", "false")
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	notified := false
	w.SetNotifier(func(string) { notified = true })
	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if notified {
		t.Errorf("notify called despite notify=false")
	}
}

func TestWatcherFetchError(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew), status: http.StatusForbidden}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	err := w.Check(t.Context())
	if err == nil {
		t.Fatal("check: want error")
	}
	doc := w.Status()
	if doc.LastError == "" || doc.Checks != 0 {
		t.Errorf("status = %+v", doc)
	}
}

func TestWatcherNoMagnets(t *testing.T) {
	fake := &fakeBooktracker{body: `<html><body>зарегистрируйтесь</body></html>`}
	w, _ := newWatcherWithServer(t, fake)
	err := w.Check(t.Context())
	if err == nil {
		t.Fatal("check: want error")
	}
	if doc := w.Status(); doc.LastError == "" {
		t.Errorf("status = %+v", doc)
	}
}

func TestWatcherNoURL(t *testing.T) {
	st := newTestStore(t)
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_URL", "")
	w := NewWatcher(st, nil)
	err := w.Check(t.Context())
	if err == nil {
		t.Fatal("check: want error")
	}
}

func TestWatcherInvalidURLNoRequests(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_URL", "не-url")
	err := w.Check(t.Context())
	if err == nil {
		t.Fatal("check: want error")
	}
	fake.mu.Lock()
	reqs := fake.reqs
	fake.mu.Unlock()
	if reqs != 0 {
		t.Errorf("server requests = %d, want 0", reqs)
	}
}
