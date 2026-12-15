package bot

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func recordedChats(t *testing.T, st *store.Store) []int64 {
	t.Helper()
	var out []int64
	err := st.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("tgchats"))
		if bucket == nil {
			return nil
		}
		return bucket.ForEach(func(k, _ []byte) error {
			id, err := strconv.ParseInt(string(k), 10, 64)
			if err == nil {
				out = append(out, id)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestRecordChatSkipsDeniedUsers(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "100")
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	ctx := context.Background()

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 555, 555, "Война"))
	if !contains(texts(f.snapshot(), "sendMessage"), accessDeniedText) {
		t.Fatal("denied user must get the access denied reply")
	}
	if chats := recordedChats(t, b.st); len(chats) != 0 {
		t.Fatalf("denied chat recorded: %v", chats)
	}

	b.handleUpdate(ctx, api, bs, msgUpdate(2, 100, 100, "Война"))
	if chats := recordedChats(t, b.st); !slices.Contains(chats, int64(100)) {
		t.Fatalf("allowed chat not recorded: %v", chats)
	}
}

func TestNotifyChatsSkipsChatsOfDeniedUsers(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "100")
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	ctx := context.Background()

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 555, 555, "Война"))
	b.handleUpdate(ctx, api, bs, msgUpdate(2, 100, 100, "Война"))

	open := loadBotSettings(b.st, b.cfg).clampDefaults()
	open.allowedUsers = nil
	got := notifyChats(b.st, open)
	if slices.Contains(got, int64(555)) {
		t.Fatalf("stranger chat leaked into notifications: %v", got)
	}
	if !slices.Contains(got, int64(100)) {
		t.Fatalf("allowed chat missing from notifications: %v", got)
	}
}

func TestPollWarnsAboutOpenBot(t *testing.T) {
	b, f, _ := newTestBot(t)
	var logs syncLogBuffer
	b.log = slog.New(slog.NewTextHandler(&logs, nil))
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	f.queue(msgUpdate(41, 100, 100, "/start"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Poll(ctx) }()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if containsAny(f.snapshot(), "Добро пожаловать") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("poll error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("poll did not stop after cancel")
	}
	if !strings.Contains(logs.String(), "open to everyone") {
		t.Fatalf("open-bot warning missing: %q", logs.String())
	}
}

func TestWarnOpenBotOnce(t *testing.T) {
	b, _, _ := newTestBot(t)
	var logs syncLogBuffer
	b.log = slog.New(slog.NewTextHandler(&logs, nil))
	open := loadBotSettings(b.st, b.cfg).clampDefaults()
	open.allowedUsers = nil
	b.warnOpenBot(open)
	b.warnOpenBot(open)
	if n := strings.Count(logs.String(), "open to everyone"); n != 1 {
		t.Fatalf("warning logged %d times, want 1: %q", n, logs.String())
	}

	b2, _, _ := newTestBot(t)
	var logs2 syncLogBuffer
	b2.log = slog.New(slog.NewTextHandler(&logs2, nil))
	setSetting(t, b2.st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "100")
	bs := loadBotSettings(b2.st, b2.cfg).clampDefaults()
	b2.warnOpenBot(bs)
	if strings.Contains(logs2.String(), "open to everyone") {
		t.Fatalf("warning expected only for an empty allowlist: %q", logs2.String())
	}
}
