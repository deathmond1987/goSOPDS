// Package converter provides in-process conversion of FB2 books using the
// vendored fb2cng engine.
package converter

import (
	"context"
	"fmt"
	"log/slog"

	cli "github.com/urfave/cli/v3"

	"fbc/config"
	"fbc/convert"
	"fbc/state"
)

const (
	// FormatEPUB requests EPUB 2.0 output.
	FormatEPUB = "epub2"
	// FormatEPUB3 requests EPUB 3 output.
	FormatEPUB3 = "epub3"
	// FormatKFX requests Kindle KFX output.
	FormatKFX = "kfx"
)

// Converter converts a single FB2 file into the requested format, writing the
// result to the exact outPath.
type Converter interface {
	Convert(ctx context.Context, src, outPath, format string) error
}

type fb2cng struct {
	log *slog.Logger
}

// New returns a Converter backed by the vendored fb2cng engine. A nil logger
// selects slog.Default().
func New(log *slog.Logger) Converter {
	if log == nil {
		log = slog.Default()
	}
	return &fb2cng{log: log}
}

func (c *fb2cng) Convert(ctx context.Context, src, outPath, format string) error {
	switch format {
	case FormatEPUB, FormatEPUB3, FormatKFX:
	default:
		return fmt.Errorf("converter: unsupported format %q", format)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = state.ContextWithEnv(ctx)
	env := state.EnvFromContext(ctx)
	cfg, err := config.LoadConfiguration("")
	if err != nil {
		return fmt.Errorf("converter: load configuration: %w", err)
	}
	env.Cfg = cfg
	env.Log = newZapLogger(c.log)
	cmd := &cli.Command{
		Name:   "convert",
		Action: convert.Run,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "to", Value: FormatEPUB},
			&cli.BoolFlag{Name: "ebook"},
			&cli.StringFlag{Name: "asin"},
			&cli.StringFlag{Name: "compression"},
			&cli.BoolFlag{Name: "no-cover"},
			&cli.StringFlag{Name: "output-file"},
			&cli.BoolFlag{Name: "nodirs"},
			&cli.BoolFlag{Name: "overwrite"},
			&cli.StringFlag{Name: "force-zip-cp"},
			&cli.StringFlag{Name: "config"},
		},
	}
	args := []string{"gosopds", "--to", format, "--output-file", outPath, "--overwrite", src}
	if err := cmd.Run(ctx, args); err != nil {
		return fmt.Errorf("converter: %w", err)
	}
	return nil
}
