// Package dedupe groups books that share a normalized title and author set.
package dedupe

import (
	"sort"
	"strings"

	"gosopds/internal/store"
)

// Key returns the identity of a book: its normalized title plus the sorted,
// normalized author names. Books with the same key are duplicates.
func Key(b store.Book) string {
	auth := make([]string, 0, len(b.Authors))
	for _, a := range b.Authors {
		a = strings.ToUpper(strings.TrimSpace(a))
		if a != "" {
			auth = append(auth, a)
		}
	}
	sort.Strings(auth)
	return strings.ToUpper(strings.TrimSpace(b.Title)) + "\x00" + strings.Join(auth, ",")
}

// Item is a book together with the number of duplicates folded into it.
type Item struct {
	Book    store.Book
	Doubles int
}

// Collapse folds consecutive duplicates across the whole list, keeping the
// first book of every run and counting the rest as its Doubles. Callers that
// paginate over the result never produce empty or short pages, because the
// page count is derived from the folded list, not from the raw books.
func Collapse(books []store.Book) []Item {
	items := make([]Item, 0, len(books))
	var prevKey string
	for i, b := range books {
		k := Key(b)
		if i > 0 && k == prevKey {
			items[len(items)-1].Doubles++
			continue
		}
		items = append(items, Item{Book: b})
		prevKey = k
	}
	return items
}

// Window collapses duplicates inside the half-open range [start, end) of books,
// keeping the first book of every run and counting the rest as its Doubles.
//
// When overlap is true and start is not zero, the range is widened by one book
// to the left so a run that started on the previous page is still folded into
// this page, and that leading book is then dropped from the result. Duplicates
// sitting just past end are folded into the last item as well, so a book keeps
// its counter on the page where it first appears.
func Window(books []store.Book, start, end int, overlap bool) []Item {
	if start < 0 {
		start = 0
	}
	if end > len(books) {
		end = len(books)
	}
	lead := overlap && start > 0
	if lead {
		start--
	}
	if start >= end {
		return nil
	}
	items := make([]Item, 0, end-start)
	var prevKey string
	for i := start; i < end; i++ {
		k := Key(books[i])
		if len(items) > 0 && k == prevKey {
			items[len(items)-1].Doubles++
			continue
		}
		items = append(items, Item{Book: books[i]})
		prevKey = k
	}
	for i := end; i < len(books) && Key(books[i]) == prevKey; i++ {
		items[len(items)-1].Doubles++
	}
	if lead && len(items) > 0 {
		items = items[1:]
	}
	return items
}
