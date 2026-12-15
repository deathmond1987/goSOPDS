package web

import (
	"net/http"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/settings"
	"gosopds/internal/store"
)

var liveKeys = []string{
	"GOSOPDS_BOOK_EXTENSIONS",
	"GOSOPDS_INPX_ENABLE",
	"GOSOPDS_INPX_SKIP_UNCHANGED",
	"GOSOPDS_INPX_TEST_ZIP",
	"GOSOPDS_INPX_TEST_FILES",
	"GOSOPDS_SCAN_WATCH",
	"GOSOPDS_SCAN_WATCH_INTERVAL",
}

func putTestSettings(t *testing.T, st *store.Store, vals map[string]string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("settings"))
		if err != nil {
			return err
		}
		for k, v := range vals {
			if err := b.Put([]byte(k), []byte(v)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLiveKeysRegistry(t *testing.T) {
	for _, k := range liveKeys {
		d, ok := settings.DefByKey(k)
		if !ok {
			t.Fatalf("key %s missing from registry", k)
		}
		if !d.Live {
			t.Errorf("%s must be live", k)
		}
		if d.Restart {
			t.Errorf("%s must not require restart", k)
		}
	}
	for _, k := range []string{"GOSOPDS_TEMP_DIR", "GOSOPDS_COVER_THUMB_SIZE", "GOSOPDS_SCAN_SCHEDULED", "GOSOPDS_SCAN_START_DIRECTLY"} {
		d, ok := settings.DefByKey(k)
		if !ok {
			t.Fatalf("key %s missing from registry", k)
		}
		if !d.Restart || d.Live {
			t.Errorf("%s must stay restart-only: restart=%v live=%v", k, d.Restart, d.Live)
		}
	}
}

func TestApplyLiveOverridesPicksUpStoreChanges(t *testing.T) {
	st, _ := seedStore(t)
	putTestSettings(t, st, map[string]string{
		"GOSOPDS_INPX_ENABLE":         "false",
		"GOSOPDS_INPX_TEST_ZIP":       "true",
		"GOSOPDS_BOOK_EXTENSIONS":     ".fb2",
		"GOSOPDS_SCAN_WATCH_INTERVAL": "15",
		"GOSOPDS_SCAN_WATCH":          "false",
		"GOSOPDS_TEMP_DIR":            "/other",
		"GOSOPDS_COVER_THUMB_SIZE":    "500",
	})

	base := config.Config{
		TempDir: "/tmp/base", BookExtensions: ".pdf .fb2",
		InpxEnable: true, InpxSkip: true,
		CoverThumbSize: 300, ScanWatch: true, ScanWatchInterval: 60 * time.Second,
	}

	live := base
	ApplyLiveOverrides(&live, st)
	if live.InpxEnable {
		t.Errorf("InpxEnable = true, want false from store")
	}
	if !live.InpxTestZip {
		t.Errorf("InpxTestZip = false, want true from store")
	}
	if live.BookExtensions != ".fb2" {
		t.Errorf("BookExtensions = %q, want .fb2", live.BookExtensions)
	}
	if live.ScanWatchInterval != 15*time.Second {
		t.Errorf("ScanWatchInterval = %v, want 15s", live.ScanWatchInterval)
	}
	if live.ScanWatch {
		t.Errorf("ScanWatch = true, want false from store")
	}
	if live.TempDir != "/tmp/base" {
		t.Errorf("TempDir = %q, live apply must not touch restart-only keys", live.TempDir)
	}
	if live.CoverThumbSize != 300 {
		t.Errorf("CoverThumbSize = %d, live apply must not touch restart-only keys", live.CoverThumbSize)
	}

	full := base
	ApplyConfigOverrides(&full, st)
	if full.TempDir != "/other" || full.CoverThumbSize != 500 {
		t.Errorf("startup apply must take restart-only keys: temp=%q thumb=%d", full.TempDir, full.CoverThumbSize)
	}
	if full.InpxEnable {
		t.Errorf("startup apply must take live keys too: InpxEnable = %v", full.InpxEnable)
	}
	if full.BookExtensions != ".fb2" || full.ScanWatchInterval != 15*time.Second {
		t.Errorf("startup apply must take live keys: ext=%q interval=%v", full.BookExtensions, full.ScanWatchInterval)
	}
}

func TestAdminSettingsLiveKeysReportedWithoutRestart(t *testing.T) {
	_, srv := seedStore(t)
	for _, k := range liveKeys {
		if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": k, "value": defaultTestValue(t, k)}); w.Code != http.StatusOK {
			t.Fatalf("put %s: %d %s", k, w.Code, w.Body.String())
		}
	}
	var resp settingsResp
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	for _, k := range liveKeys {
		it := findSetting(t, resp, k)
		if it.Restart {
			t.Errorf("%s still reports restart", k)
		}
		if !it.Live {
			t.Errorf("%s does not report live", k)
		}
	}
}

func defaultTestValue(t *testing.T, key string) string {
	t.Helper()
	d, ok := settings.DefByKey(key)
	if !ok {
		t.Fatalf("key %s missing", key)
	}
	switch d.Type {
	case "bool":
		return "true"
	case "int":
		if key == "GOSOPDS_SCAN_WATCH_INTERVAL" {
			return "30"
		}
		return "7"
	default:
		return ".fb2 .epub"
	}
}

func TestRootLibIsNotAnAdminSetting(t *testing.T) {
	_, srv := seedStore(t)
	if _, ok := settings.DefByKey("GOSOPDS_ROOT_LIB"); ok {
		t.Fatal("GOSOPDS_ROOT_LIB must not be an admin setting")
	}
	var resp settingsResp
	decode(t, doGetAdmin(t, srv, "/api/admin/settings"), &resp)
	for _, it := range resp.Items {
		if it.Key == "GOSOPDS_ROOT_LIB" {
			t.Fatalf("GOSOPDS_ROOT_LIB still listed: %+v", it)
		}
	}
	if w := doReqAdmin(t, srv, http.MethodPut, "/api/admin/settings", map[string]string{"key": "GOSOPDS_ROOT_LIB", "value": "/x"}); w.Code != http.StatusBadRequest {
		t.Fatalf("put code = %d, want 400", w.Code)
	}
}
