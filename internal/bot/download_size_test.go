package bot

import (
	"context"
	"testing"

	"gosopds/internal/store"
)

func TestDownloadRejectsOversizedFileBeforeReading(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_MAXFILESIZE", "5")
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	ctx := context.Background()

	b.handleUpdate(ctx, api, bs, cbUpdate(1, 100, 10, 555, "book_"+string(store.UIDKey(1))))
	calls := f.snapshot()
	edits := texts(calls, "editMessageText")
	if !contains(edits, "Файл слишком большой") || contains(edits, "Ошибка при отправке файла") {
		t.Fatalf("oversized file must be rejected before reading: %q", edits)
	}
	if n := len(callsOf(calls, "sendDocument")); n != 0 {
		t.Fatalf("sendDocument must not be called for an oversized file, got %d", n)
	}
}

func TestDownloadSendsFileWithinLimit(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_MAXFILESIZE", "100")
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	ctx := context.Background()

	b.handleUpdate(ctx, api, bs, cbUpdate(1, 100, 10, 555, "book_"+string(store.UIDKey(1))))
	calls := f.snapshot()
	docs := callsOf(calls, "sendDocument")
	if len(docs) != 1 || docs[0].FileSize != len("content-of-1") {
		t.Fatalf("file within limit must be sent: %+v", docs)
	}
	if contains(texts(calls, "editMessageText"), "Файл слишком большой") {
		t.Fatalf("file within limit must not be rejected: %q", texts(calls, "editMessageText"))
	}
}
