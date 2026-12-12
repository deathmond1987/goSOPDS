package charset

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

func encode(t *testing.T, enc *charmap.Charmap, s string) []byte {
	t.Helper()
	out, _, err := transform.Bytes(enc.NewEncoder(), []byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const body = "<FictionBook><title-info><book-title>Привет, мир</book-title>" +
	"<author><first-name>Иван</first-name><last-name>Петров</last-name></author>" +
	"</title-info></FictionBook>"

func TestToUTF8DeclaredCP1251(t *testing.T) {
	src := `<?xml version="1.0" encoding="windows-1251"?>` + "\n" + body
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + body
	if got := string(ToUTF8(encode(t, charmap.Windows1251, src))); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8DeclaredKOI8R(t *testing.T) {
	src := `<?xml version="1.0" encoding="koi8-r"?>` + "\n" + body
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + body
	if got := string(ToUTF8(encode(t, charmap.KOI8R, src))); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8UndeclaredFallsBackToCP1251(t *testing.T) {
	if got := string(ToUTF8(encode(t, charmap.Windows1251, body))); got != body {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8RepairsMisdeclaredCP1251(t *testing.T) {
	src := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + body
	if got := string(ToUTF8(encode(t, charmap.Windows1251, src))); got != src {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8UnknownDeclarationFallsBack(t *testing.T) {
	src := `<?xml version="1.0" encoding="x-euc-jp"?>` + "\n" + body
	got := ToUTF8(encode(t, charmap.Windows1251, src))
	if !utf8.Valid(got) {
		t.Fatal("result is not valid utf-8")
	}
	if !strings.Contains(string(got), "Привет, мир") {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(string(got), "x-euc-jp") {
		t.Fatalf("declaration was not rewritten: %q", got)
	}
}

func TestToUTF8KeepsUTF8(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + body
	if got := string(ToUTF8([]byte(src))); got != src {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8KeepsASCII(t *testing.T) {
	src := `<?xml version="1.0" encoding="utf-8"?><book>hello world</book>`
	if got := string(ToUTF8([]byte(src))); got != src {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8KeepsASCIIDespiteCP1251Declaration(t *testing.T) {
	src := []byte(`<?xml version="1.0" encoding="windows-1251"?>` + "\n<book>plain ascii</book>")
	if got := ToUTF8(src); string(got) != string(src) {
		t.Fatalf("got %q", got)
	}
}
