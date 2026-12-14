package converter

import (
	"context"
	"os"
	"slices"
	"sync"
)

// FakeCall records a single Convert invocation.
type FakeCall struct {
	Src     string
	OutPath string
	Format  string
}

// FakeConverter is a Converter test double. When Err is set, Convert returns
// it without writing output; otherwise Content (if non-nil) is written to the
// requested output path.
type FakeConverter struct {
	mu      sync.Mutex
	Err     error
	Content []byte
	calls   []FakeCall
}

func (f *FakeConverter) Convert(ctx context.Context, src, outPath, format string) error {
	f.mu.Lock()
	f.calls = append(f.calls, FakeCall{Src: src, OutPath: outPath, Format: format})
	err, content := f.Err, f.Content
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if content != nil {
		if werr := os.WriteFile(outPath, content, 0o644); werr != nil {
			return werr
		}
	}
	return nil
}

// Calls returns a copy of the recorded Convert invocations.
func (f *FakeConverter) Calls() []FakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}
