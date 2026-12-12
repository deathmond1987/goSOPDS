package config

import (
	"testing"
	"time"
)

func TestLoadWatchDefaults(t *testing.T) {
	t.Setenv("GOSOPDS_SCAN_START_DIRECTLY", "")
	t.Setenv("GOSOPDS_SCAN_WATCH", "")
	t.Setenv("GOSOPDS_SCAN_WATCH_INTERVAL", "")
	cfg := Load()
	if !cfg.ScanStartDirectly {
		t.Fatalf("ScanStartDirectly = false, want true")
	}
	if !cfg.ScanWatch {
		t.Fatalf("ScanWatch = false, want true")
	}
	if cfg.ScanWatchInterval != 60*time.Second {
		t.Fatalf("ScanWatchInterval = %s, want 60s", cfg.ScanWatchInterval)
	}
}

func TestLoadWatchInterval(t *testing.T) {
	t.Setenv("GOSOPDS_SCAN_WATCH_INTERVAL", "3s")
	if got := Load().ScanWatchInterval; got != 60*time.Second {
		t.Fatalf("interval = %s, want 60s fallback", got)
	}
	t.Setenv("GOSOPDS_SCAN_WATCH_INTERVAL", "90s")
	if got := Load().ScanWatchInterval; got != 90*time.Second {
		t.Fatalf("interval = %s, want 90s", got)
	}
}
