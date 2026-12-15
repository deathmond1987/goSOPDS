package config

import (
	"testing"
	"time"
)

func TestEnvBoolLenientDialect(t *testing.T) {
	for _, v := range []string{"true", "1", "yes", "on", "TRUE", "Yes", " ON "} {
		t.Setenv("GOSOPDS_TEST_BOOL", v)
		if !envBool("GOSOPDS_TEST_BOOL", false) {
			t.Errorf("envBool(%q, false) = false, want true", v)
		}
	}
	for _, v := range []string{"false", "0", "no", "off", "FALSE", "No", " Off "} {
		t.Setenv("GOSOPDS_TEST_BOOL", v)
		if envBool("GOSOPDS_TEST_BOOL", true) {
			t.Errorf("envBool(%q, true) = true, want false", v)
		}
	}
}

func TestEnvBoolGarbageKeepsDefault(t *testing.T) {
	t.Setenv("GOSOPDS_TEST_BOOL", "maybe")
	if !envBool("GOSOPDS_TEST_BOOL", true) {
		t.Error("garbage must keep default true")
	}
	if envBool("GOSOPDS_TEST_BOOL", false) {
		t.Error("garbage must keep default false")
	}
}

func TestLoadScanScheduledDefaultOff(t *testing.T) {
	if (Load()).ScanScheduled {
		t.Fatal("GOSOPDS_SCAN_SCHEDULED must default to false")
	}
	t.Setenv("GOSOPDS_SCAN_SCHEDULED", "true")
	if !(Load()).ScanScheduled {
		t.Fatal("GOSOPDS_SCAN_SCHEDULED=true must enable the scheduled scan")
	}
}

func TestLoadBoolEnvLenient(t *testing.T) {
	t.Setenv("GOSOPDS_TELEBOT_ENABLE", "no")
	if (Load()).TelebotEnable {
		t.Fatal("GOSOPDS_TELEBOT_ENABLE=no must disable the bot")
	}
	t.Setenv("GOSOPDS_TELEBOT_ENABLE", "off")
	if (Load()).TelebotEnable {
		t.Fatal("GOSOPDS_TELEBOT_ENABLE=off must disable the bot")
	}
	t.Setenv("GOSOPDS_INPX_ENABLE", "yes")
	if !(Load()).InpxEnable {
		t.Fatal("sanity: yes must keep default true")
	}
	t.Setenv("GOSOPDS_INPX_TEST_ZIP", "on")
	if !(Load()).InpxTestZip {
		t.Fatal("GOSOPDS_INPX_TEST_ZIP=on must enable test zip")
	}
	t.Setenv("GOSOPDS_TELEBOT_ENABLE", "maybe")
	if !(Load()).TelebotEnable {
		t.Fatal("garbage must keep the default (true)")
	}
}

func TestLoadIntEnvGarbageFallsBackToDefaults(t *testing.T) {
	t.Setenv("GOSOPDS_SCAN_WORKERS", "abc")
	t.Setenv("GOSOPDS_COVER_THUMB_SIZE", "xyz")
	t.Setenv("GOSOPDS_COVER_QUALITY", "q")
	t.Setenv("GOSOPDS_TELEBOT_MAXFILESIZE", "big")
	t.Setenv("GOSOPDS_SCAN_LOG_EVERY", "5x")
	t.Setenv("GOSOPDS_SCAN_WATCH_INTERVAL", "fast")
	c := Load()
	if c.ScanWorkers < 1 {
		t.Errorf("workers = %d, want >= 1", c.ScanWorkers)
	}
	if c.CoverThumbSize != 300 || c.CoverQuality != 75 {
		t.Errorf("thumb/quality = %d/%d, want 300/75", c.CoverThumbSize, c.CoverQuality)
	}
	if c.TelebotMaxFileSize != 52428800 {
		t.Errorf("maxfilesize = %d, want 52428800", c.TelebotMaxFileSize)
	}
	if c.ScanLogEvery != 5*time.Second || c.ScanWatchInterval != 60*time.Second {
		t.Errorf("durations = %v/%v, want 5s/60s", c.ScanLogEvery, c.ScanWatchInterval)
	}
}

func TestLoadIntEnvValidPassthrough(t *testing.T) {
	t.Setenv("GOSOPDS_SCAN_WORKERS", "8")
	t.Setenv("GOSOPDS_COVER_THUMB_SIZE", " 400 ")
	t.Setenv("GOSOPDS_TELEBOT_MAXFILESIZE", "1024")
	c := Load()
	if c.ScanWorkers != 8 || c.CoverThumbSize != 400 || c.TelebotMaxFileSize != 1024 {
		t.Errorf("cfg = %+v, want workers=8 thumb=400 maxfilesize=1024", c)
	}
}

func TestLoadScanWorkersAutoWithinBounds(t *testing.T) {
	t.Setenv("GOSOPDS_SCAN_WORKERS", "")
	if n := Load().ScanWorkers; n < 1 || n > scanWorkerMax {
		t.Fatalf("auto workers = %d, want 1..%d", n, scanWorkerMax)
	}
}

func TestParseCPUMaxV2(t *testing.T) {
	for _, c := range []struct {
		data string
		want int
		ok   bool
	}{
		{"max 100000", 0, false},
		{"100000 100000", 1, true},
		{"250000 100000", 3, true},
		{"150000 100000", 2, true},
		{"50000 100000", 1, true},
		{"", 0, false},
		{"max", 0, false},
		{"abc 100000", 0, false},
		{"100000 0", 0, false},
	} {
		got, ok := parseCPUMaxV2(c.data)
		if got != c.want || ok != c.ok {
			t.Errorf("parseCPUMaxV2(%q) = %d,%v; want %d,%v", c.data, got, ok, c.want, c.ok)
		}
	}
}

func TestParseCPUCFSV1(t *testing.T) {
	for _, c := range []struct {
		quota, period string
		want          int
		ok            bool
	}{
		{"-1", "100000", 0, false},
		{"200000", "100000", 2, true},
		{"150000", "100000", 2, true},
		{"50000", "100000", 1, true},
		{"abc", "100000", 0, false},
		{"100000", "0", 0, false},
	} {
		got, ok := parseCPUCFSV1(c.quota, c.period)
		if got != c.want || ok != c.ok {
			t.Errorf("parseCPUCFSV1(%q,%q) = %d,%v; want %d,%v", c.quota, c.period, got, ok, c.want, c.ok)
		}
	}
}
