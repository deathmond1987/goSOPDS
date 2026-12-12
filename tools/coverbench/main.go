package main

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/image/draw"
)

const (
	thumbSize      = 300
	quality        = 75
	collectionSize = 1_500_000
)

var lanczos3 = &draw.Kernel{Support: 3, At: func(t float64) float64 {
	if t == 0 {
		return 1
	}
	if t >= 3 {
		return 0
	}
	tpi := math.Pi * t
	return math.Sin(tpi) * math.Sin(tpi/3) / (tpi * tpi / 3)
}}

func main() {
	dir := "tools/coverbench/testdata"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(files) == 0 {
		fmt.Fprintln(os.Stderr, "no input files")
		os.Exit(1)
	}

	var sizes []int
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			fmt.Printf("skip %-45s (%v)\n", filepath.Base(f), err)
			continue
		}
		thumb := resize(img, thumbSize)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: quality}); err != nil {
			fmt.Printf("encode error %s: %v\n", f, err)
			os.Exit(1)
		}
		sizes = append(sizes, buf.Len())
		fmt.Printf("%-45s src=%7d  thumb=%6d  (%dx%d)\n",
			filepath.Base(f), len(data), buf.Len(),
			thumb.Bounds().Dx(), thumb.Bounds().Dy())
	}

	if len(sizes) == 0 {
		fmt.Fprintln(os.Stderr, "no decodable images")
		os.Exit(1)
	}

	sort.Ints(sizes)
	var sum int
	for _, s := range sizes {
		sum += s
	}
	avg := sum / len(sizes)
	median := sizes[len(sizes)/2]

	fmt.Printf("\nsamples=%d avg=%d median=%d min=%d max=%d bytes\n",
		len(sizes), avg, median, sizes[0], sizes[len(sizes)-1])
	fmt.Printf("projection for %d books: avg=%.1f GiB median=%.1f GiB\n",
		collectionSize,
		float64(avg)*collectionSize/(1<<30),
		float64(median)*collectionSize/(1<<30))
}

func resize(src image.Image, max int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return src
	}
	longest := w
	if h > longest {
		longest = h
	}
	scale := float64(max) / float64(longest)
	nw := int(float64(w)*scale + 0.5)
	nh := int(float64(h)*scale + 0.5)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	lanczos3.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}
