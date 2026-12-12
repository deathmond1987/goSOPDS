package testcorpus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gosopds/internal/bookmeta"
)

func TestGenerateCorpus(t *testing.T) {
	root := t.TempDir()
	man, err := Generate(root, Corpus())
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Books) != 6 {
		t.Fatalf("books = %d, want 6", len(man.Books))
	}
	for _, b := range man.Books {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(b.Path))); err != nil {
			t.Errorf("missing %s: %v", b.Path, err)
		}
	}
	if _, ok := man.ByName("master"); !ok {
		t.Error("manifest lost book master")
	}
	if _, ok := man.ByName("nope"); ok {
		t.Error("manifest has unknown book")
	}
	if man.Books[0].Size <= 0 {
		t.Error("size not recorded")
	}
}

func TestCorpusFB2Parses(t *testing.T) {
	root := t.TempDir()
	man, err := Generate(root, Corpus())
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range Corpus() {
		if sp.Format != FB2 && sp.Format != EPUB {
			continue
		}
		book, ok := man.ByName(sp.Name)
		if !ok {
			t.Fatalf("%s not in manifest", sp.Name)
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(book.Path)))
		if err != nil {
			t.Fatal(err)
		}
		meta, err := bookmeta.Parse(data, sp.Name+"."+string(sp.Format))
		if err != nil {
			t.Fatalf("%s: parse: %v", sp.Name, err)
		}
		n := bookmeta.Normalize(meta, nil)
		if n.Title != sp.Title {
			t.Errorf("%s: title = %q, want %q", sp.Name, n.Title, sp.Title)
		}
		if len(n.Authors) != 1 || n.Authors[0] != flipAuthor(sp.Author) {
			t.Errorf("%s: authors = %v, want [%s]", sp.Name, n.Authors, flipAuthor(sp.Author))
		}
		if len(sp.Genres) > 0 && len(n.Genres) == 0 {
			t.Errorf("%s: genres lost", sp.Name)
		}
		if sp.Annotation != "" && !strings.Contains(n.Annotation, "дьявола") && !strings.Contains(n.Annotation, "Роман") {
			t.Errorf("%s: annotation = %q", sp.Name, n.Annotation)
		}
		if sp.Series != "" && (!n.HasSeries || n.SeriesTitle != sp.Series) {
			t.Errorf("%s: series = %q/%v", sp.Name, n.SeriesTitle, n.HasSeries)
		}
		if sp.Date != "" && n.DocDate != sp.Date {
			t.Errorf("%s: docdate = %q, want %q", sp.Name, n.DocDate, sp.Date)
		}
	}
}

func TestCorpusDeterministic(t *testing.T) {
	a, err := Generate(t.TempDir(), Corpus())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(t.TempDir(), Corpus())
	if err != nil {
		t.Fatal(err)
	}
	a.Root, b.Root = "", ""
	if len(a.Books) != len(b.Books) {
		t.Fatalf("len %d != %d", len(a.Books), len(b.Books))
	}
	for i := range a.Books {
		if a.Books[i].Name != b.Books[i].Name || a.Books[i].Title != b.Books[i].Title {
			t.Errorf("book %d differs: %+v vs %+v", i, a.Books[i], b.Books[i])
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	root := t.TempDir()
	man, err := Generate(root, Corpus())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := man.Write(path); err != nil {
		t.Fatal(err)
	}
	got, err := ReadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Books) != len(man.Books) {
		t.Fatalf("books = %d, want %d", len(got.Books), len(man.Books))
	}
	if got.Books[0].Title != man.Books[0].Title {
		t.Errorf("title = %q", got.Books[0].Title)
	}
}
func flipAuthor(name string) string {
	parts := strings.Fields(name)
	if len(parts) < 2 {
		return name
	}
	return parts[len(parts)-1] + " " + strings.Join(parts[:len(parts)-1], " ")
}
