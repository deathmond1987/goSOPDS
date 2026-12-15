package logging

import (
	"bytes"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	var buf bytes.Buffer
	New(&buf).With("component", "watch").Info("started", "interval", time.Minute)

	want := regexp.MustCompile(`^\[watch\] INFO \d{2}:\d{2}:\d{2} started interval=1m0s$`)
	got := strings.TrimRight(buf.String(), "\n")
	if !want.MatchString(got) {
		t.Fatalf("got %q", got)
	}
}

func TestNoComponent(t *testing.T) {
	var buf bytes.Buffer
	New(&buf).Error("boom")

	want := regexp.MustCompile(`^\[-\] ERROR \d{2}:\d{2}:\d{2} boom$`)
	got := strings.TrimRight(buf.String(), "\n")
	if !want.MatchString(got) {
		t.Fatalf("got %q", got)
	}
}

func TestAttrsAfterMessage(t *testing.T) {
	var buf bytes.Buffer
	New(&buf).With("component", "scan").Info("scan finished", "added", 3, "elapsed", 11*time.Second)

	got := strings.TrimRight(buf.String(), "\n")
	if !strings.HasSuffix(got, "scan finished added=3 elapsed=11s") {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(got, "component=") {
		t.Fatalf("component leaked into attrs: %q", got)
	}
}

func TestQuotedValues(t *testing.T) {
	var buf bytes.Buffer
	New(&buf).With("component", "bot").Info("idle", "reason", "no token: set GOSOPDS_TELEBOT_API_TOKEN")

	got := strings.TrimRight(buf.String(), "\n")
	if !strings.Contains(got, `reason="no token: set GOSOPDS_TELEBOT_API_TOKEN"`) {
		t.Fatalf("got %q", got)
	}
}

func TestLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, slog.HandlerOptions{Level: slog.LevelWarn}).With("component", "cron")
	log.Debug("hidden")
	log.Info("also hidden")
	log.Warn("shown")

	got := strings.TrimRight(buf.String(), "\n")
	if strings.Contains(got, "hidden") || !strings.Contains(got, "[cron] WARN") || !strings.Contains(got, "shown") {
		t.Fatalf("got %q", got)
	}
}

func TestDiscard(t *testing.T) {
	Discard().Info("silent", "component", "x")
}
