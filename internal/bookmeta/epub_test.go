package bookmeta

import (
	"testing"
)

const testFooNS = "http://example.com/test/foo"

const containerNS = "urn:oasis:names:tc:opendocument:xmlns:container"

func buildEPUB(t *testing.T, container string, opfs map[string]string) []byte {
	t.Helper()
	entries := map[string]string{"mimetype": epubMIME}
	if container != "" {
		entries["META-INF/container.xml"] = container
	}
	for name, body := range opfs {
		entries[name] = body
	}
	return zipBytes(t, entries)
}

func opfDoc(extraNS, metaBody string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="` + opfNS + `" xmlns:dc="` + dcNS + `"` + extraNS + `>
<metadata>` + metaBody + `</metadata>
</package>`
}

func containerDoc(rootfile string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="` + containerNS + `">
<rootfiles><rootfile ` + rootfile + ` /></rootfiles>
</container>`
}

func bareContainerDoc() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="` + containerNS + `"><rootfiles/></container>`
}

func validRootfile(path string) string {
	return `full-path="` + path + `" media-type="` + opfMIME + `"`
}

func parseOneEPUB(t *testing.T, data []byte) *Meta {
	t.Helper()
	m, err := Parse(data, "book.epub")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEPUBDescriptionKeepsTextAfterNestedMarkup(t *testing.T) {
	data := buildEPUB(t, "", map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:description>Часть 1<br/>Часть 2</dc:description>`),
	})
	if got := parseOneEPUB(t, data).Description; got != "Часть 1Часть 2" {
		t.Errorf("desc: %q", got)
	}
}

func TestEPUBDescriptionJoinsParagraphs(t *testing.T) {
	data := buildEPUB(t, "", map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:description><p>Первый</p><p>Второй</p></dc:description>`),
	})
	if got := parseOneEPUB(t, data).Description; got != "ПервыйВторой" {
		t.Errorf("desc: %q", got)
	}
}

func TestEPUBForeignElementWithSameLocalDoesNotTruncate(t *testing.T) {
	data := buildEPUB(t, "", map[string]string{
		"OEBPS/content.opf": opfDoc(` xmlns:foo="`+testFooNS+`"`,
			`<dc:description>Начало<foo:description>Середина</foo:description>Конец</dc:description>`),
	})
	if got := parseOneEPUB(t, data).Description; got != "НачалоСерединаКонец" {
		t.Errorf("desc: %q", got)
	}
}

func TestEPUBNestedDCFieldDoesNotHijackCapture(t *testing.T) {
	data := buildEPUB(t, "", map[string]string{
		"OEBPS/content.opf": opfDoc("",
			`<dc:creator>Иван Петров</dc:creator>`+
				`<dc:description>Шесть<dc:creator>Второстепенный</dc:creator>Хвост</dc:description>`),
	})
	m := parseOneEPUB(t, data)
	if len(m.Authors) != 1 || m.Authors[0].Name != "Иван Петров" {
		t.Errorf("authors: %+v", m.Authors)
	}
	if got := m.Description; got != "ШестьВторостепенныйХвост" {
		t.Errorf("desc: %q", got)
	}
}

func TestEPUBContainerMissingEntryFallsBackToOpf(t *testing.T) {
	data := buildEPUB(t, containerDoc(validRootfile("OEBPS/gone.opf")), map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:title>Найден в архиве</dc:title>`),
	})
	if got := parseOneEPUB(t, data).Title; got != "Найден в архиве" {
		t.Errorf("title: %q", got)
	}
}

func TestEPUBContainerWrongMediaTypeFallsBackToOpf(t *testing.T) {
	data := buildEPUB(t,
		containerDoc(`full-path="OEBPS/content.opf" media-type="application/xml"`),
		map[string]string{
			"OEBPS/content.opf": opfDoc("", `<dc:title>Найден в архиве</dc:title>`),
		})
	if got := parseOneEPUB(t, data).Title; got != "Найден в архиве" {
		t.Errorf("title: %q", got)
	}
}

func TestEPUBContainerWithoutRootfileFallsBackToOpf(t *testing.T) {
	data := buildEPUB(t, bareContainerDoc(), map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:title>Найден в архиве</dc:title>`),
	})
	if got := parseOneEPUB(t, data).Title; got != "Найден в архиве" {
		t.Errorf("title: %q", got)
	}
}

func TestEPUBContainerUnparsableFallsBackToOpf(t *testing.T) {
	data := buildEPUB(t, "<container><rootfiles>", map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:title>Найден в архиве</dc:title>`),
	})
	if got := parseOneEPUB(t, data).Title; got != "Найден в архиве" {
		t.Errorf("title: %q", got)
	}
}

func TestEPUBContainerValidRootfileWinsOverStrayOpf(t *testing.T) {
	data := buildEPUB(t, containerDoc(validRootfile("OEBPS/content.opf")), map[string]string{
		"OEBPS/content.opf": opfDoc("", `<dc:title>Из контейнера</dc:title>`),
		"OEBPS/extra.opf":   opfDoc("", `<dc:title>Из блуждающего OPF</dc:title>`),
	})
	if got := parseOneEPUB(t, data).Title; got != "Из контейнера" {
		t.Errorf("title: %q", got)
	}
}

func TestEPUBMultipleOpfWithoutContainerFails(t *testing.T) {
	data := buildEPUB(t, "", map[string]string{
		"a/content.opf": opfDoc("", `<dc:title>Один</dc:title>`),
		"b/content.opf": opfDoc("", `<dc:title>Два</dc:title>`),
	})
	if _, err := Parse(data, "book.epub"); err == nil {
		t.Fatal("expected error for multiple opf without container")
	}
}

func TestEPUBContainerMissingEntryWithoutOpfFails(t *testing.T) {
	data := buildEPUB(t, containerDoc(validRootfile("OEBPS/gone.opf")), map[string]string{
		"OEBPS/cover.xhtml": "<html/>",
	})
	if _, err := Parse(data, "book.epub"); err == nil {
		t.Fatal("expected error for missing rootfile and no opf")
	}
}
