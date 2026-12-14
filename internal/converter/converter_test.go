package converter

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestConvertMinimal(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("testdata", "min.fb2"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ format, ext string }{
		{FormatEPUB, ".epub"},
		{FormatEPUB3, ".epub3"},
		{FormatKFX, ".kfx"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out"+tc.ext)
			if err := New(nil).Convert(context.Background(), src, out, tc.format); err != nil {
				t.Fatalf("convert %s: %v", tc.format, err)
			}
			fi, err := os.Stat(out)
			if err != nil {
				t.Fatalf("output not found: %v", err)
			}
			if fi.Size() == 0 {
				t.Fatal("output is empty")
			}
		})
	}
}

func TestConvertUnsupportedFormat(t *testing.T) {
	err := New(nil).Convert(context.Background(), "x.fb2", filepath.Join(t.TempDir(), "out.bin"), "mobi")
	if err == nil {
		t.Fatal("expected error for unsupported format")
	}
}

func TestConvertMissingSource(t *testing.T) {
	err := New(nil).Convert(context.Background(), filepath.Join("testdata", "nope.fb2"), filepath.Join(t.TempDir(), "out.epub"), FormatEPUB)
	if err == nil {
		t.Fatal("expected error for missing source")
	}
}

func TestConvertCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	src, _ := filepath.Abs(filepath.Join("testdata", "min.fb2"))
	err := New(nil).Convert(ctx, src, filepath.Join(t.TempDir(), "out.epub"), FormatEPUB)
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}
