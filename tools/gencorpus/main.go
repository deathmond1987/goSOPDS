package main

import (
	"flag"
	"fmt"
	"os"

	"gosopds/internal/testcorpus"
)

func main() {
	out := flag.String("out", "", "каталог для записи корпуса")
	manifest := flag.String("manifest", "", "путь для манифеста JSON")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "usage: gencorpus -out DIR [-manifest FILE]")
		os.Exit(2)
	}
	man, err := testcorpus.Generate(*out, testcorpus.Corpus())
	if err != nil {
		fmt.Fprintln(os.Stderr, "gencorpus:", err)
		os.Exit(1)
	}
	if *manifest != "" {
		if err := man.Write(*manifest); err != nil {
			fmt.Fprintln(os.Stderr, "gencorpus:", err)
			os.Exit(1)
		}
	}
	fmt.Printf("gosopds: corpus: %d books -> %s\n", len(man.Books), *out)
}
