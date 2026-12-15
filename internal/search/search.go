package search

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

const cliOpenTimeout = 2 * time.Second

func lockError(path string, err error) error {
	if errors.Is(err, bolt.ErrTimeout) {
		return fmt.Errorf("database %s is locked by another process (stop the server, or run on a copy): %w", path, err)
	}
	return err
}

func openDB(timeout time.Duration) (*store.Store, error) {
	path := config.Load().DBPath()
	st, err := store.OpenWithTimeout(path, timeout)
	if err != nil {
		return nil, lockError(path, err)
	}
	return st, nil
}

func Run(ctx context.Context, args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "reindex":
		return reindex(ctx)
	case "query":
		return query(args[1:])
	case "facets":
		return facets(args[1:])
	default:
		fmt.Fprintln(os.Stderr, "usage: gosopds search <reindex|query|facets>")
		fmt.Fprintln(os.Stderr, "  gosopds search reindex")
		fmt.Fprintln(os.Stderr, "  gosopds search query <m|b|e|a|s|g> <terms>")
		fmt.Fprintln(os.Stderr, "  gosopds search facets <lang_code> [chars]")
		return nil
	}
}

func reindex(ctx context.Context) error {
	st, err := openDB(cliOpenTimeout)
	if err != nil {
		return err
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("component", "search")
	stats, err := ReindexAll(ctx, st, log)
	if err != nil {
		return err
	}
	fmt.Printf("reindex: books=%d tokens=%d facets=%d backfilled=%d\n", stats.Books, stats.Tokens, stats.Facets, stats.Backfilled)
	return nil
}

func query(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: gosopds search query <m|b|e|a|s|g> <terms>")
	}
	code := args[0]
	terms := strings.Join(args[1:], " ")
	st, err := openDB(cliOpenTimeout)
	if err != nil {
		return err
	}
	defer st.Close()
	var books []store.Book
	err = st.View(func(tx *bolt.Tx) error {
		var err error
		switch code {
		case "m", "b", "e":
			kind, _ := ParseKind(code)
			books, err = SearchBooks(tx, kind, terms)
		case "a":
			books, err = SearchBooksByAuthor(tx, terms)
		case "s":
			books, err = SearchBooksBySeries(tx, terms)
		case "g":
			books, err = SearchBooksByGenre(tx, terms)
		default:
			err = fmt.Errorf("unknown searchtype %q (m|b|e|a|s|g)", code)
		}
		return err
	})
	if err != nil {
		return err
	}
	books = filterAvailBooks(books)
	for _, b := range books {
		fmt.Printf("%d\t%d\t%s\t%s\n", b.UID, b.LangCode, b.Docdate, b.Title)
	}
	fmt.Printf("total: %d\n", len(books))
	return nil
}

func facets(args []string) error {
	lang := 0
	chars := ""
	if len(args) > 0 {
		if _, err := fmt.Sscanf(args[0], "%d", &lang); err != nil {
			return fmt.Errorf("bad lang code %q", args[0])
		}
	}
	if len(args) > 1 {
		chars = args[1]
	}
	st, err := openDB(cliOpenTimeout)
	if err != nil {
		return err
	}
	defer st.Close()
	var groups []FacetGroup
	err = st.View(func(tx *bolt.Tx) error {
		var err error
		groups, err = FacetGroups(tx, lang, chars)
		return err
	})
	if err != nil {
		return err
	}
	books := 0
	for _, g := range groups {
		books += g.Count
	}
	for _, g := range groups {
		fmt.Printf("%s\t%d\n", g.Key, g.Count)
	}
	fmt.Printf("groups: %d books: %d\n", len(groups), books)
	return nil
}
