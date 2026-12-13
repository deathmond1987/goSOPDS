package booktracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
	"gosopds/internal/torrent"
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
	w := NewWatcher(st, nil)
	w.SetPreviewFn(func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error) {
		return &torrent.PreviewInfo{
			Name:      "Тестовая раздача",
			Size:      600 << 30,
			FileCount: 2,
			Files:     []string{"a.fb2", "b.fb2"},
		}, nil
	})
	return w, srv
}

func TestLoadSettingsDefaults(t *testing.T) {
	st := newTestStore(t)
	s := LoadSettings(st)
	if !s.Enabled || s.URL != defaultTopicURL || s.ApplyMode != ApplyModeConfirm || !s.Notify {
		t.Errorf("defaults = %+v", s)
	}
	if s.MaxSizeGB != 2048 || s.MaxFiles != 20000 {
		t.Errorf("sanity defaults = %+v", s)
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

func TestLoadSettingsDBBoolDialect(t *testing.T) {
	st := newTestStore(t)
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"true", true}, {"TRUE", true}, {" 1 ", true}, {"yes", true}, {"Yes", true}, {"on", true},
		{"false", false}, {"FALSE", false}, {"0", false}, {"no", false}, {"off", false},
		{"", true}, {"мб", true}, {"2", true}, {"enabled", true},
	} {
		setSetting(t, st, "GOSOPDS_BOOKTRACKER_ENABLE", tc.value)
		setSetting(t, st, "GOSOPDS_BOOKTRACKER_NOTIFY", tc.value)
		s := LoadSettings(st)
		if s.Enabled != tc.want || s.Notify != tc.want {
			t.Errorf("DB %q: enabled=%v notify=%v, want %v", tc.value, s.Enabled, s.Notify, tc.want)
		}
	}
}

func TestLoadSettingsIntervalStrict(t *testing.T) {
	st := newTestStore(t)
	for _, bad := range []string{"60abc", "90 000", "1e3", "0x40", "60.5", "abc"} {
		setSetting(t, st, "GOSOPDS_BOOKTRACKER_INTERVAL", bad)
		if s := LoadSettings(st); s.Interval != defaultInterval {
			t.Errorf("interval %q = %v, want default %v", bad, s.Interval, defaultInterval)
		}
	}
	setSetting(t, st, "GOSOPDS_BOOKTRACKER_INTERVAL", "900")
	if s := LoadSettings(st); s.Interval != 900*time.Second {
		t.Errorf("interval = %v, want %v", s.Interval, 900*time.Second)
	}
}

func TestParseIntervalSeconds(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"60", 60}, {"900", 900}, {" 3600 ", 3600}, {"007", 7},
	} {
		got, err := parseIntervalSeconds(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("parseIntervalSeconds(%q) = %d, %v; want %d", tc.raw, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "60abc", "90 000", "1e3", "0x40", "60.5", "abc", "0", "-5"} {
		if got, err := parseIntervalSeconds(bad); err == nil {
			t.Errorf("parseIntervalSeconds(%q) = %d, want error", bad, got)
		}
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
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "true")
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

func TestWatcherConfirmMode(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	applied := false
	w.SetOnApply(func(string) { applied = true })
	var notified []string
	w.SetNotifier(func(text string) { notified = append(notified, text) })

	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if applied {
		t.Error("onApply called in confirm mode")
	}
	if got := getSetting(t, w.st, magnetKey); !strings.Contains(got, testHashOld) {
		t.Errorf("magnet changed in confirm mode: %q", got)
	}
	doc := w.Status()
	if doc.Pending == nil || doc.Pending.Hash != testHashNew {
		t.Fatalf("pending = %+v", doc.Pending)
	}
	if doc.Pending.Name != "Тестовая раздача" || doc.Pending.FileCount != 2 || doc.Pending.GateErr != "" || !doc.Pending.PreviewOK {
		t.Errorf("pending data = %+v", doc.Pending)
	}
	if len(notified) != 1 || !strings.Contains(notified[0], testHashNew) || !strings.Contains(notified[0], "Тестовая раздача") {
		t.Errorf("notified = %v", notified)
	}
	// повторная проверка не дублирует уведомление и pending
	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("repeat check: %v", err)
	}
	if len(notified) != 1 {
		t.Errorf("duplicate notify: %v", notified)
	}
}

func TestWatcherAutoModeGateFailure(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "true")
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	w.SetPreviewFn(func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error) {
		return nil, errors.New("метаданные не получены")
	})
	applied := false
	w.SetOnApply(func(string) { applied = true })
	var notified []string
	w.SetNotifier(func(text string) { notified = append(notified, text) })

	err := w.Check(t.Context())
	if err == nil || !strings.Contains(err.Error(), "не применено") {
		t.Fatalf("check err = %v", err)
	}
	if applied {
		t.Error("onApply called despite gate failure")
	}
	if got := getSetting(t, w.st, magnetKey); !strings.Contains(got, testHashOld) {
		t.Errorf("magnet changed despite gate failure: %q", got)
	}
	if len(notified) != 1 || !strings.Contains(notified[0], "НЕ применено") {
		t.Errorf("notified = %v", notified)
	}
	if doc := w.Status(); doc.Pending == nil || doc.Pending.GateErr == "" {
		t.Errorf("pending = %+v", doc.Pending)
	}
}

func TestWatcherAutoModeGateSizeLimit(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "true")
	setSetting(t, w.st, "GOSOPDS_BOOKTRACKER_MAX_SIZE_GB", "100")
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	w.SetPreviewFn(func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error) {
		return &torrent.PreviewInfo{Name: "huge", Size: 500 << 30, FileCount: 3, Files: []string{"x"}}, nil
	})
	applied := false
	w.SetOnApply(func(string) { applied = true })
	if err := w.Check(t.Context()); err == nil {
		t.Fatal("check: want gate error")
	}
	if applied {
		t.Error("onApply called despite size limit")
	}
}

func TestWatcherApplyPending(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	var appliedMagnet string
	w.SetOnApply(func(m string) { appliedMagnet = m })
	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := w.ApplyPending(t.Context()); err != nil {
		t.Fatalf("apply pending: %v", err)
	}
	if !strings.Contains(appliedMagnet, testHashNew) || !strings.Contains(getSetting(t, w.st, magnetKey), testHashNew) {
		t.Errorf("magnet not applied: %q", appliedMagnet)
	}
	if doc := w.Status(); doc.Pending != nil || doc.AppliedHash != testHashNew || doc.Updates != 1 {
		t.Errorf("status = %+v", doc)
	}
}

func TestApplyPendingNone(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	err := w.ApplyPending(t.Context())
	if err == nil || !strings.Contains(err.Error(), "нет обновления") {
		t.Fatalf("apply pending = %v", err)
	}
}

func TestApplyPendingGateReject(t *testing.T) {
	fake := &fakeBooktracker{body: topicHTML(testHashNew)}
	w, _ := newWatcherWithServer(t, fake)
	setSetting(t, w.st, magnetKey, "magnet:?xt=urn:btih:"+testHashOld)
	w.SetPreviewFn(func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error) {
		return &torrent.PreviewInfo{Name: "evil", Size: 1, FileCount: 1, Files: []string{"../../etc/cron.d/x"}}, nil
	})
	if err := w.Check(t.Context()); err != nil {
		t.Fatalf("check: %v", err)
	}
	applied := false
	w.SetOnApply(func(string) { applied = true })
	err := w.ApplyPending(t.Context())
	if err == nil || !strings.Contains(err.Error(), "sanity-гейт") {
		t.Fatalf("apply pending = %v", err)
	}
	if applied {
		t.Error("onApply called despite gate reject")
	}
}

func TestNormalizeApplyMode(t *testing.T) {
	for in, want := range map[string]string{
		"true": ApplyModeAuto, "1": ApplyModeAuto, "yes": ApplyModeAuto, "ON": ApplyModeAuto,
		"false": ApplyModeOff, "0": ApplyModeOff, "off": ApplyModeOff,
		"confirm": ApplyModeConfirm, "Confirm": ApplyModeConfirm,
	} {
		got, ok := normalizeApplyMode(in)
		if !ok || got != want {
			t.Errorf("normalizeApplyMode(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "мб", "2", "yesno"} {
		if _, ok := normalizeApplyMode(in); ok {
			t.Errorf("normalizeApplyMode(%q): want invalid", in)
		}
	}
}

func TestValidatePreview(t *testing.T) {
	ok := &torrent.PreviewInfo{Name: "a", Size: 10, FileCount: 1, Files: []string{"dir/a.fb2"}}
	if err := validatePreview(ok, 2048, 20000); err != nil {
		t.Errorf("valid preview: %v", err)
	}
	if err := validatePreview(nil, 2048, 20000); err == nil {
		t.Error("nil preview: want error")
	}
	big := &torrent.PreviewInfo{Size: 3 << 30, FileCount: 1, Files: []string{"a"}}
	if err := validatePreview(big, 2, 20000); err == nil {
		t.Error("size limit: want error")
	}
	many := &torrent.PreviewInfo{Size: 1, FileCount: 30000, Files: []string{"a"}}
	if err := validatePreview(many, 2048, 20000); err == nil {
		t.Error("file count limit: want error")
	}
	for _, bad := range []string{"../evil.fb2", "/etc/passwd", "a/../../b"} {
		p := &torrent.PreviewInfo{Size: 1, FileCount: 1, Files: []string{bad}}
		if err := validatePreview(p, 2048, 20000); err == nil {
			t.Errorf("path %q: want error", bad)
		}
	}
}

func TestHumanSize(t *testing.T) {
	for in, want := range map[int64]string{
		0: "0 Б", 512: "512 Б", 1500: "1.5 КБ", 1500000000: "1.5 ГБ",
	} {
		if got := humanSize(in); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", in, got, want)
		}
	}
}
