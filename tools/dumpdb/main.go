package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

type catOut struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Parent  string `json:"parent"`
	CatType int    `json:"cat_type"`
	Size    int64  `json:"size"`
}

func main() {
	path := flag.String("db", "", "path to sopds.bolt")
	out := flag.String("out", "", "output JSONL file")
	flag.Parse()
	if *path == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: dumpdb -db <path> -out <file>")
		os.Exit(1)
	}
	f, err := os.Create(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	db, err := bolt.Open(*path, 0o600, &bolt.Options{ReadOnly: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer db.Close()
	err = db.View(func(tx *bolt.Tx) error {
		byUID := map[uint64]string{}
		if b := tx.Bucket([]byte("uidmap")); b != nil {
			b.ForEach(func(k, v []byte) error {
				if len(v) == 8 {
					byUID[binary.BigEndian.Uint64(v)] = string(k)
				}
				return nil
			})
		}
		var cats []catOut
		if b := tx.Bucket([]byte("catalog")); b != nil {
			b.ForEach(func(k, v []byte) error {
				var n store.CatalogNode
				if json.Unmarshal(v, &n) == nil {
					cats = append(cats, catOut{n.Path, n.Name, n.Parent, n.CatType, n.Size})
				}
				return nil
			})
		}
		sort.Slice(cats, func(i, j int) bool { return cats[i].Path < cats[j].Path })
		for _, c := range cats {
			enc.Encode(map[string]any{"kind": "catalog", "catalog": c})
		}
		n := 0
		if bb := tx.Bucket([]byte("books")); bb != nil {
			errB := bb.ForEach(func(k, v []byte) error {
				var bk store.Book
				if json.Unmarshal(v, &bk) == nil {
					n++
					enc.Encode(map[string]any{
						"kind":     "book",
						"identity": byUID[bk.UID],
						"book":     bk,
					})
				}
				return nil
			})
			if errB != nil {
				return errB
			}
		}
		fmt.Fprintf(os.Stderr, "books dumped: %d\n", n)
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
