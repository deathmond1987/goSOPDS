package main

import (
	"archive/zip"
	"bytes"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	format := flag.String("format", "epub", "epub или mobi")
	fail := flag.Bool("fail", false, "завершиться с ошибкой, не создавая выход")
	flag.Parse()
	args := flag.Args()
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: stubconvert [-format epub|mobi] [-fail] SRC DST")
		os.Exit(2)
	}
	src, dst := args[0], args[1]
	if *fail {
		fmt.Fprintln(os.Stderr, "stubconvert: requested failure")
		os.Exit(1)
	}
	in, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stubconvert: read src:", err)
		os.Exit(1)
	}
	var data []byte
	switch strings.ToLower(*format) {
	case "mobi":
		data = mobiStub(in)
	case "epub":
		data = epubStub(in)
	default:
		fmt.Fprintln(os.Stderr, "stubconvert: unknown format", *format)
		os.Exit(2)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "stubconvert: write dst:", err)
		os.Exit(1)
	}
}

func epubStub(src []byte) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string][]byte{
		"META-INF/container.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`),
		"content.opf": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uid">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>stub</dc:title><dc:language>en</dc:language>
</metadata>
<manifest><item id="c1" href="chapter1.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="c1"/></spine>
</package>`),
		"chapter1.xhtml": []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>stub</title></head><body><p>%d bytes converted</p></body></html>`, len(src))),
	}
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "stubconvert:", err)
			os.Exit(1)
		}
		if _, err := w.Write(data); err != nil {
			fmt.Fprintln(os.Stderr, "stubconvert:", err)
			os.Exit(1)
		}
	}
	if err := zw.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "stubconvert:", err)
		os.Exit(1)
	}
	return buf.Bytes()
}

func mobiStub(src []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString("BOOKMOBI")
	var name [8]byte
	copy(name[:], "stubconv")
	buf.Write(name[:])
	buf.Write([]byte{0, 0, 0, 0, 0, 0, 0, 40})
	buf.Write([]byte{0, 0, 0, 0xff, 0xff, 0xff, 0xff})
	buf.Write([]byte(fmt.Sprintf("converted %d bytes", len(src))))
	return buf.Bytes()
}
