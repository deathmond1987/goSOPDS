package serve

import (
	"io"
	"log/slog"
	"testing"

	"github.com/robfig/cron/v3"
	"gosopds/internal/config"
)

func TestScanCronSpec(t *testing.T) {
	c := cron.New()
	cfg := config.Config{ScanShedMin: "0", ScanShedHour: "03", ScanShedDay: "10", ScanShedDow: "*"}
	if got := scanCronSpec(cfg); got != "0 03 10 * *" {
		t.Fatalf("spec = %q, want %q", got, "0 03 10 * *")
	}
	if _, err := c.AddFunc(scanCronSpec(cfg), func() {}); err != nil {
		t.Fatalf("default spec invalid: %v", err)
	}
	cfg2 := config.Config{ScanShedMin: "*/5", ScanShedHour: "4", ScanShedDay: "1", ScanShedDow: "mon-fri"}
	if got := scanCronSpec(cfg2); got != "*/5 4 1 * mon-fri" {
		t.Fatalf("spec = %q", got)
	}
	if _, err := c.AddFunc(scanCronSpec(cfg2), func() {}); err != nil {
		t.Fatalf("custom spec invalid: %v", err)
	}
	bad := config.Config{ScanShedMin: "99", ScanShedHour: "03", ScanShedDay: "10", ScanShedDow: "*"}
	if _, err := c.AddFunc(scanCronSpec(bad), func() {}); err == nil {
		t.Fatal("bad spec must not parse")
	}
}

func TestNewSchedulerScanJobGated(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := config.Config{ScanShedMin: "0", ScanShedHour: "03", ScanShedDay: "10", ScanShedDow: "*"}

	off := base
	off.ScanScheduled = false
	if c := newScheduler(off, func() {}, func() {}, log); len(c.Entries()) != 1 {
		t.Fatalf("disabled: entries = %d, want 1 (purge only)", len(c.Entries()))
	}

	on := base
	on.ScanScheduled = true
	if c := newScheduler(on, func() {}, func() {}, log); len(c.Entries()) != 2 {
		t.Fatalf("enabled: entries = %d, want 2", len(c.Entries()))
	}

	badSpec := on
	badSpec.ScanShedMin = "99"
	if c := newScheduler(badSpec, func() {}, func() {}, log); len(c.Entries()) != 1 {
		t.Fatalf("bad spec: entries = %d, want 1 (purge survives)", len(c.Entries()))
	}
}
