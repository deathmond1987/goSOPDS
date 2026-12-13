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

const prose = "В далёком будущем, когда человечество освоило звёзды, казалось, что великие " +
	"открытия позади. Однако самые смелые мечтатели знали: вселенная полна " +
	"загадок, и каждая новая глава книги об устройстве мира открывала только " +
	"одну из них. Исследователи отправлялись всё дальше на восток, за пределы " +
	"известной картографии, и возвращались с рассказками о неведомых планетах, " +
	"океанах света и странных существах, живущих в тумане. Маленький корабль с " +
	"командой из пяти человек не должен был выжить в пути, но именно их история " +
	"стала главной в хрониках той экспедиции. Они прошли сквозь пояса " +
	"астероидов, потеряли связь с базой и наконец увидели систему, которой не " +
	"было ни в одном каталоге. Три планеты, огромная красная звезда и тонкое " +
	"кольцо льда, вращавшееся на краю. Учёные спорили часами: кто оставил эти " +
	"следы на спутниках, ведь они были слишком прямыми и слишком ровными, чтобы " +
	"считать их работой ветра или воды. Решение возвращаться казалось каждому " +
	"ошибочным, но долг перед базой требовал честного доклада. Так началась " +
	"история, которую до сих пор пересказывают в академиях, и каждый новый " +
	"читатель открывает в ней что-то своё: предупреждение о гордыне, надежду " +
	"или простую человеческую смелость, которая не знает границ и преград."

func TestToUTF8UndeclaredKOI8R(t *testing.T) {
	if got := string(ToUTF8(encode(t, charmap.KOI8R, prose))); got != prose {
		t.Fatalf("got %q", got[:min(len(got), 80)])
	}
}

func TestToUTF8UndeclaredISO8859_5(t *testing.T) {
	if got := string(ToUTF8(encode(t, charmap.ISO8859_5, prose))); got != prose {
		t.Fatalf("got %q", got[:min(len(got), 80)])
	}
}

func TestToUTF8UndeclaredShortKOI8R(t *testing.T) {
	if got := string(ToUTF8(encode(t, charmap.KOI8R, "Привет, мир"))); got != "Привет, мир" {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8UndeclaredCapsKOI8R(t *testing.T) {
	caps := "В ДАЛЁКОМ БУДУЩЕМ ЧЕЛОВЕЧЕСТВО ОСВОИЛО ЗВЁЗДЫ"
	if got := string(ToUTF8(encode(t, charmap.KOI8R, caps))); got != caps {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8UndeclaredDialogueKOI8R(t *testing.T) {
	src := "- Ты вообще понял, что мы сделали? - спросил инженер. - Нет, - ответил он."
	if got := string(ToUTF8(encode(t, charmap.KOI8R, src))); got != src {
		t.Fatalf("got %q", got)
	}
}

func TestToUTF8CorruptUTF8KeepsReadableText(t *testing.T) {
	data := []byte("Привет\xFF, мир — это тест")
	got := ToUTF8(data)
	if !utf8.Valid(got) {
		t.Fatal("result is not valid utf-8")
	}
	s := string(got)
	if !strings.Contains(s, "Привет") || !strings.Contains(s, "тест") {
		t.Fatalf("readable text was destroyed: %q", s)
	}
}
