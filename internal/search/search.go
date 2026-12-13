package search

import (
	"context"
	"fmt"
	"os"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func Run(ctx context.Context, args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "reindex":
		return reindex()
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

func reindex() error {
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	var stats ReindexStats
	err = st.Update(func(tx *bolt.Tx) error {
		var err error
		stats, err = Reindex(tx)
		return err
	})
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
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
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
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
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
	for _, g := range groups {
		fmt.Printf("%s\t%d\n", g.Key, g.Count)
	}
	fmt.Printf("total: %d\n", len(groups))
	return nil
}
