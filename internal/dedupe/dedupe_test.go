package dedupe

import (
	"testing"

	"gosopds/internal/store"
)

func book(uid uint64, title string, authors ...string) store.Book {
	return store.Book{UID: uid, Title: title, Authors: authors}
}

func TestKeyNormalizes(t *testing.T) {
	a := book(1, " Война и мир ", "Толстой Л", "Булгаков М")
	b := book(2, "ВОЙНА И МИР", "булгаков м", "толстой л")
	if Key(a) != Key(b) {
		t.Fatalf("keys differ: %q != %q", Key(a), Key(b))
	}
	c := book(3, "Война и мир", "Толстой Л")
	if Key(a) == Key(c) {
		t.Fatalf("author sets must differ: %q", Key(c))
	}
	d := book(4, "Война и мир")
	e := book(5, "Война и мир", "", "  ")
	if Key(d) != Key(e) {
		t.Fatalf("empty authors must be ignored: %q != %q", Key(d), Key(e))
	}
}

func TestWindowFoldsRuns(t *testing.T) {
	books := []store.Book{
		book(1, "А"), book(2, "Б"), book(3, "Б"), book(4, "Б"), book(5, "В"),
	}
	items := Window(books, 0, 5, false)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	if items[0].Doubles != 0 || items[1].Doubles != 2 || items[2].Doubles != 0 {
		t.Fatalf("doubles = %d/%d/%d, want 0/2/0", items[0].Doubles, items[1].Doubles, items[2].Doubles)
	}
	if items[1].Book.UID != 2 {
		t.Fatalf("kept uid = %d, want 2", items[1].Book.UID)
	}
}

func TestWindowOverlapsPreviousPage(t *testing.T) {
	books := []store.Book{book(1, "А"), book(2, "Б"), book(3, "Б")}
	items := Window(books, 1, 2, true)
	if len(items) != 1 || items[0].Book.UID != 2 {
		t.Fatalf("items = %+v, want single uid 2", items)
	}
	if items[0].Doubles != 1 {
		t.Fatalf("doubles = %d, want 1 (tail of the run is on the next page)", items[0].Doubles)
	}
	items = Window(books, 1, 3, true)
	if len(items) != 1 || items[0].Book.UID != 2 || items[0].Doubles != 1 {
		t.Fatalf("items = %+v, want single uid 2 with 1 double", items)
	}
	items = Window(books, 0, 2, false)
	if len(items) != 2 {
		t.Fatalf("first page must not overlap: %d items", len(items))
	}
}

func TestWindowPullsNextPageDuplicates(t *testing.T) {
	books := []store.Book{book(1, "А"), book(2, "Б"), book(3, "Б")}
	items := Window(books, 0, 2, false)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[1].Doubles != 1 {
		t.Fatalf("doubles = %d, want 1 (duplicate lives on the next page)", items[1].Doubles)
	}
}

func TestCollapseFoldsConsecutiveRuns(t *testing.T) {
	books := []store.Book{
		book(1, "А"), book(2, "Б"), book(3, "Б"), book(4, "Б"), book(5, "В"), book(6, "Б"),
	}
	items := Collapse(books)
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4 (only consecutive runs fold)", len(items))
	}
	if items[0].Doubles != 0 || items[1].Doubles != 2 || items[2].Doubles != 0 || items[3].Doubles != 0 {
		t.Fatalf("doubles = %d/%d/%d/%d, want 0/2/0/0",
			items[0].Doubles, items[1].Doubles, items[2].Doubles, items[3].Doubles)
	}
	if items[1].Book.UID != 2 {
		t.Fatalf("kept uid = %d, want 2", items[1].Book.UID)
	}
	if items[3].Book.UID != 6 {
		t.Fatalf("kept uid = %d, want 6", items[3].Book.UID)
	}
}

func TestCollapseEmpty(t *testing.T) {
	if items := Collapse(nil); len(items) != 0 {
		t.Fatalf("nil books: %d items", len(items))
	}
	if items := Collapse([]store.Book{}); len(items) != 0 {
		t.Fatalf("empty list: %d items", len(items))
	}
}

func TestWindowClampsBounds(t *testing.T) {
	books := []store.Book{book(1, "А"), book(2, "Б")}
	if items := Window(books, 0, 0, false); len(items) != 0 {
		t.Fatalf("empty window: %d items", len(items))
	}
	if items := Window(books, 5, 9, true); len(items) != 0 {
		t.Fatalf("out of range window: %d items", len(items))
	}
	if items := Window(nil, 0, 3, false); len(items) != 0 {
		t.Fatalf("nil books: %d items", len(items))
	}
	items := Window(books, -2, 10, true)
	if len(items) != 2 {
		t.Fatalf("clamped window = %d items, want 2", len(items))
	}
}
