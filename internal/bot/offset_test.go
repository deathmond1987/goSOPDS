package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/covers"
	"gosopds/internal/store"
)

func pollUntilMessage(t *testing.T, b *Bot, f *fakeTelegram, sub string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Poll(ctx) }()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if containsAny(f.snapshot(), sub) {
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
}

func countMessages(t *testing.T, f *fakeTelegram, sub string) int {
	t.Helper()
	n := 0
	for _, text := range texts(f.snapshot(), "sendMessage") {
		if strings.Contains(text, sub) {
			n++
		}
	}
	return n
}

func waitForPersistedOffset(t *testing.T, st *store.Store, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if loadUpdateOffset(st) == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("offset %d was not persisted, got %d", want, loadUpdateOffset(st))
}

func TestUpdateOffsetSurvivesRestart(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	f.queue(msgUpdate(51, 100, 100, "/start"))
	pollUntilMessage(t, b, f, "Добро пожаловать")
	waitForPersistedOffset(t, b.st, 52)

	restarted := New(b.st, covers.NewCache(b.st, b.cfg), b.cfg)
	f.queue(msgUpdate(52, 100, 100, "/help"))
	pollUntilMessage(t, restarted, f, "Результаты ограничены")

	if got := countMessages(t, f, "Добро пожаловать"); got != 1 {
		t.Fatalf("update redelivered after restart: welcome messages = %d, want 1", got)
	}
	if got := countMessages(t, f, "Результаты ограничены"); got != 1 {
		t.Fatalf("help messages = %d, want 1", got)
	}
}

func TestInitOffsetLoadsPersistedValue(t *testing.T) {
	st, cfg := seedBotStore(t)
	if err := saveUpdateOffset(st, 77); err != nil {
		t.Fatal(err)
	}
	b := New(st, covers.NewCache(st, cfg), cfg)
	b.initOffset()
	if got := b.currentOffset(); got != 77 {
		t.Fatalf("offset = %d, want 77", got)
	}

	higher := New(st, covers.NewCache(st, cfg), cfg)
	higher.setOffset(100)
	higher.initOffset()
	if got := higher.currentOffset(); got != 100 {
		t.Fatalf("initOffset lowered the offset: %d", got)
	}
}

func TestInitOffsetIgnoresGarbage(t *testing.T) {
	st, cfg := seedBotStore(t)
	err := st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("tgstate")).Put([]byte("update_offset"), []byte("not-a-number"))
	})
	if err != nil {
		t.Fatal(err)
	}
	b := New(st, covers.NewCache(st, cfg), cfg)
	b.initOffset()
	if got := b.currentOffset(); got != 0 {
		t.Fatalf("offset = %d, want 0 for a garbage value", got)
	}
}
