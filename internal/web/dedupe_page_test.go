package web

import (
	"fmt"
	"testing"

	"gosopds/internal/store"
)

func TestDedupePageNoEmptyPages(t *testing.T) {
	var all []store.Book
	for i := 0; i < 50; i++ {
		all = append(all, store.Book{UID: uint64(i + 1), Title: fmt.Sprintf("Book %d", i), Avail: 2})
	}
	for i := 50; i < 70; i++ {
		all = append(all, store.Book{UID: uint64(i + 1), Title: "Одно издание", Authors: []string{"Иванов И"}, Avail: 2})
	}
	all = append(all, store.Book{UID: 999, Title: "Недоступна", Avail: 0})
	const limit = 60
	pageBooks, doubles, total, pages, page := dedupePage(all, 1, limit)
	if total != 70 {
		t.Fatalf("total = %d, want 70 (available books, duplicates included)", total)
	}
	if pages != 1 {
		t.Fatalf("pages = %d, want 1 (counted over folded editions)", pages)
	}
	if page != 1 {
		t.Fatalf("page = %d, want 1", page)
	}
	if len(pageBooks) != 51 {
		t.Fatalf("items = %d, want 51 editions", len(pageBooks))
	}
	if got := doubles[51]; got != 20 {
		t.Fatalf("doubles[51] = %d, want 20", got)
	}
	pageBooks, _, _, pages, page = dedupePage(all, 2, limit)
	if page != 1 || pages != 1 || len(pageBooks) != 51 {
		t.Fatalf("clamped page = %d of %d with %d items, want 1 of 1 with 51", page, pages, len(pageBooks))
	}
}

func TestDedupePageMultiPage(t *testing.T) {
	var all []store.Book
	for i := 0; i < 10; i++ {
		all = append(all, store.Book{UID: uint64(i + 1), Title: fmt.Sprintf("Book %d", i), Avail: 2})
	}
	for i := 10; i < 15; i++ {
		all = append(all, store.Book{UID: uint64(i + 1), Title: "Дубликат", Authors: []string{"Петров П"}, Avail: 2})
	}
	_, _, _, pages, _ := dedupePage(all, 1, 4)
	if pages != 3 {
		t.Fatalf("pages = %d, want 3 (11 editions over limit 4)", pages)
	}
	sum := 0
	for p := 1; p <= pages; p++ {
		pageBooks, _, _, _, _ := dedupePage(all, p, 4)
		if len(pageBooks) == 0 {
			t.Fatalf("page %d is empty", p)
		}
		sum += len(pageBooks)
	}
	if sum != 11 {
		t.Fatalf("items across pages = %d, want 11", sum)
	}
}

func TestDedupePageEmptyAndClamp(t *testing.T) {
	pageBooks, doubles, total, pages, page := dedupePage(nil, 1, 10)
	if len(pageBooks) != 0 || total != 0 || pages != 0 || page != 1 || len(doubles) != 0 {
		t.Fatalf("empty list: items=%d total=%d pages=%d page=%d", len(pageBooks), total, pages, page)
	}
	one := []store.Book{{UID: 1, Title: "А", Avail: 2}}
	pageBooks, _, total, pages, page = dedupePage(one, 99, 10)
	if len(pageBooks) != 1 || total != 1 || pages != 1 || page != 1 {
		t.Fatalf("clamped page: items=%d total=%d pages=%d page=%d", len(pageBooks), total, pages, page)
	}
}
