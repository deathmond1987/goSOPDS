package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"gosopds/internal/covers"
)

func pageTestResults(count int) []searchResultItem {
	var data []bookInfo
	for i := 1; i <= count; i++ {
		data = append(data, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %02d", i)})
	}
	return []searchResultItem{{Type: "title", Name: "Книга 01", Data: data}}
}

func pageTestBooks(count int) []bookInfo {
	var books []bookInfo
	for i := 1; i <= count; i++ {
		books = append(books, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %02d", i)})
	}
	return books
}

func TestSearchResultsClampOutOfRangePage(t *testing.T) {
	f := newFormatter(4, 300, nil)
	results := pageTestResults(6)

	for _, page := range []int{-1, 0, 1, 3, 7, 999} {
		res := f.formatSearchResults(results, "title", "книга", page, nil)
		if res.TotalBooks != 6 {
			t.Fatalf("page %d: TotalBooks = %d, want 6", page, res.TotalBooks)
		}
		if !strings.Contains(res.Text, "Найденные книги") {
			t.Fatalf("page %d: text = %q", page, res.Text)
		}
		if keyboard := f.createInlineKeyboard(results, page, "книга"); len(keyboard) == 0 {
			t.Fatalf("page %d: empty keyboard", page)
		}
	}
}

func TestSeriesBooksClampOutOfRangePage(t *testing.T) {
	f := newFormatter(4, 300, nil)
	books := pageTestBooks(3)

	for _, page := range []int{-1, 1, 7, 999} {
		res := f.formatSeriesBooks(books, "Творения", page, nil)
		if res.TotalBooks != 3 {
			t.Fatalf("page %d: TotalBooks = %d, want 3", page, res.TotalBooks)
		}
		if !strings.Contains(res.Text, "Творения") {
			t.Fatalf("page %d: text = %q", page, res.Text)
		}
		if keyboard := f.createSeriesBooksKeyboard(books, "Творения", page); len(keyboard) == 0 {
			t.Fatalf("page %d: empty keyboard", page)
		}
	}
}

func TestPollSurvivesPanickingUpdate(t *testing.T) {
	var books []seedBook
	for i := 1; i <= 12; i++ {
		books = append(books, seedBook{
			uid:   uint64(i),
			title: fmt.Sprintf("Книга %02d", i),
			auth:  "Автор А",
			ext:   "fb2",
			genre: "classic",
			lang:  "ru",
		})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "2")
	bs := loadBotSettings(st, cfg).clampDefaults()
	b.token, b.apiBase, b.proxy = bs.token, bs.apiBase, bs.proxy
	b.api = newAPIClient(bs.apiBase, bs.token, bs.proxy)
	b.meDone = true
	b.fm.queryHashCache = nil
	f.queue(msgUpdate(31, 100, 100, "Книга"), msgUpdate(32, 100, 100, "/start"))

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Poll(ctx) }()

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if containsAny(f.snapshot(), "Добро пожаловать") {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("poll error: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("poll did not stop after cancel")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("poll stopped on a panicking update and never processed /start")
}
