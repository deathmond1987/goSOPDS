package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/booktracker"
	"gosopds/internal/config"
	"gosopds/internal/store"
	"gosopds/internal/torrent"
)

type telegramRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (r *telegramRecorder) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		if strings.Contains(req.URL.Path, "/sendMessage") {
			r.mu.Lock()
			r.messages = append(r.messages, req.Form.Get("chat_id")+": "+req.Form.Get("text"))
			r.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
	}
}

func (r *telegramRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.messages)
}

func setBTSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
	if err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAttachBooktrackerNotifierRespectsTelebotEnable(t *testing.T) {
	cases := []struct {
		name    string
		enabled bool
		want    int
		noWarn  bool
	}{
		{"bot disabled", false, 0, true},
		{"bot enabled", true, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hash := strings.Repeat("a", 40)
			topic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(w, `<a href="magnet:?xt=urn:btih:`+hash+`&dn=Book">скачать</a>`)
			}))
			defer topic.Close()
			tg := &telegramRecorder{}
			tgServer := httptest.NewServer(tg.handler())
			defer tgServer.Close()

			st, err := store.Open(filepath.Join(t.TempDir(), "bt.bolt"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { st.Close() })
			setBTSetting(t, st, "GOSOPDS_BOOKTRACKER_URL", topic.URL+"/viewtopic.php?t=123")
			setBTSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
			setBTSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", tgServer.URL)
			setBTSetting(t, st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "111")

			var logBuf bytes.Buffer
			lg := slog.New(slog.NewTextHandler(&logBuf, nil))
			bg := newBGGroup(context.Background())
			defer bg.cancel()
			applied := make(chan string, 1)
			w := booktracker.NewWatcher(st, discardLog())
			w.SetPreviewFn(func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error) {
				return &torrent.PreviewInfo{Name: "Book", Size: 1 << 30, FileCount: 1, Files: []string{"a.fb2"}}, nil
			})
			setBTSetting(t, st, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", "true")
			attachBooktracker(w, st, config.Config{TelebotEnable: tc.enabled}, bg, lg, func() {
				select {
				case applied <- "magnet":
				default:
				}
			})

			if err := w.Check(context.Background()); err != nil {
				t.Fatalf("Check: %v", err)
			}
			select {
			case <-applied:
			case <-time.After(2 * time.Second):
				t.Fatal("onApply was not called — the watcher did not detect the update")
			}

			deadline := time.Now().Add(2 * time.Second)
			for tg.count() < tc.want && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(200 * time.Millisecond)
			if got := tg.count(); got != tc.want {
				t.Fatalf("sendMessage calls = %d, want %d", got, tc.want)
			}
			if tc.noWarn && strings.Contains(logBuf.String(), "не удалось отправить уведомление") {
				t.Fatalf("delivery failure logged while the bot is disabled: %s", logBuf.String())
			}
		})
	}
}
