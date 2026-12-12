package covers

import (
	"bytes"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	thumbSize   = 300
	jpegQuality = 75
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

func encodeThumb(img image.Image, size, quality int) ([]byte, error) {
	if size <= 0 {
		size = thumbSize
	}
	if quality <= 0 || quality > 100 {
		quality = jpegQuality
	}
	thumb := resize(img, size)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var mimeByFormat = map[string]string{
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"gif":  "image/gif",
	"webp": "image/webp",
}

func coverMime(format string) string {
	if m, ok := mimeByFormat[format]; ok {
		return m
	}
	return "application/octet-stream"
}
