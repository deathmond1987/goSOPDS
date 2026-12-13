package dedupe

import (
	"fmt"
	"testing"

	"gosopds/internal/store"
)

// V3 — пагинация по свёрнутым изданиям: ни одной пустой страницы,
// сумма items по страницам равна числу изданий.
func TestVerifyCollapseNoEmptyPages(t *testing.T) {
	books := make([]store.Book, 0, 70)
	for i := 0; i < 50; i++ {
		books = append(books, store.Book{UID: uint64(i + 1), Title: fmt.Sprintf("Уникальная книга %d", i)})
	}
	for i := 50; i < 70; i++ {
		books = append(books, store.Book{UID: uint64(i + 1), Title: "Одно издание", Authors: []string{"Иванов И"}})
	}
	const limit = 60
	items := Collapse(books)
	pages := (len(items) + limit - 1) / limit
	t.Logf("изданий=%d pages=%d limit=%d", len(items), pages, limit)
	if pages != 1 {
		t.Errorf("pages = %d, want 1", pages)
	}

	got := 0
	for page := 1; page <= pages; page++ {
		start := (page - 1) * limit
		if start > len(items) {
			start = len(items)
		}
		end := start + limit
		if end > len(items) {
			end = len(items)
		}
		if end-start == 0 {
			t.Errorf("страница %d пуста", page)
		}
		got += end - start
	}
	if got != len(items) {
		t.Errorf("сумма items по страницам = %d, want %d", got, len(items))
	}
}

// V4 — короткая страница: дубли, попавшие за конец окна, «съедаются» последним
// элементом, а lead-сброс выбрасывает первый.
func TestVerifyWindowShortPage(t *testing.T) {
	books := []store.Book{
		{UID: 1, Title: "А"},
		{UID: 2, Title: "Б"},
		{UID: 3, Title: "В"},
		{UID: 4, Title: "Дубликат", Authors: []string{"Иванов И"}},
		{UID: 5, Title: "Дубликат", Authors: []string{"Иванов И"}},
		{UID: 6, Title: "Дубликат", Authors: []string{"Иванов И"}},
	}
	p1 := Window(books, 0, 3, false)
	p2 := Window(books, 3, 6, true)
	t.Logf("стр.1 (0..3) = %d items, стр.2 (3..6, overlap) = %d items", len(p1), len(p2))
	for _, it := range p2 {
		t.Logf("  стр.2: uid=%d title=%s doubles=%d", it.Book.UID, it.Book.Title, it.Doubles)
	}
	if len(p2) == 0 {
		t.Errorf("BUG: страница 2 пустая — книги 4..6 недостижимы")
	}
}
