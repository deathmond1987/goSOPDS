package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/settings"
	"gosopds/internal/store"
)

type adminSettingItem struct {
	settings.Def
	Value    string `json:"value"`
	Modified bool   `json:"modified"`
}

func bucketSettingGet(b *bolt.Bucket, key string) (string, bool) {
	if b == nil {
		return "", false
	}
	raw := b.Get([]byte(key))
	if raw == nil {
		return "", false
	}
	var rec store.Setting
	if err := json.Unmarshal(raw, &rec); err == nil {
		return rec.Value, true
	}
	return string(raw), true
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.adminSettingsList(w, r)
	case http.MethodPut:
		s.adminSettingsSave(w, r)
	case http.MethodDelete:
		s.adminSettingsReset(w, r)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) adminSettingsList(w http.ResponseWriter, r *http.Request) {
	items := make([]adminSettingItem, 0, len(settings.Registry))
	_ = s.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		for _, d := range settings.Registry {
			it := adminSettingItem{Def: d, Value: d.Default}
			if v, ok := bucketSettingGet(b, d.Key); ok {
				it.Value = v
				it.Modified = v != d.Default
				if d.Secret {
					it.Value = ""
				}
			}
			items = append(items, it)
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type adminSettingSaveReq struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (s *Server) adminSettingsSave(w http.ResponseWriter, r *http.Request) {
	var req adminSettingSaveReq
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	d, ok := settings.DefByKey(req.Key)
	if !ok {
		writeErr(w, http.StatusBadRequest, "unknown setting key")
		return
	}
	if d.Secret && strings.TrimSpace(req.Value) == "" {
		writeErr(w, http.StatusBadRequest, "secret value must not be empty: use reset to clear "+d.Key)
		return
	}
	value, err := settings.Validate(d, req.Value)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid value for "+d.Key+" ("+d.Type+")")
		return
	}
	oldValue := ""
	_ = s.st.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket([]byte("settings")).Get([]byte(d.Key)); v != nil {
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				oldValue = rec.Value
			}
		}
		return nil
	})
	rec := store.Setting{Value: value, UpdateTime: store.NowRFC3339()}
	raw, _ := json.Marshal(rec)
	err = s.st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Put([]byte(d.Key), raw)
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	if d.Key == "GOSOPDS_TORRENT_MAGNET" && s.tr != nil && value != oldValue {
		if strings.TrimSpace(value) == "" {
			go s.tr.Stop()
		} else {
			syncCtx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
			go func() {
				defer cancel()
				_ = s.tr.Resync(syncCtx)
			}()
		}
	}
	respValue := value
	if d.Secret {
		respValue = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": d.Key, "value": respValue})
}

func (s *Server) adminSettingsReset(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if _, ok := settings.DefByKey(key); !ok {
		writeErr(w, http.StatusBadRequest, "unknown setting key")
		return
	}
	err := s.st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Delete([]byte(key))
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": key})
}

func parseBoolSetting(key, v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	slog.Warn("web: invalid boolean setting value, keeping current", "key", key, "value", v)
	return def
}

func parseIntSetting(v string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	return n, true
}

func SeedConverterSettings(st *store.Store) {
	seed := func(key string) {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			return
		}
		_ = st.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte("settings"))
			if b == nil {
				return nil
			}
			if _, ok := bucketSettingGet(b, key); ok {
				return nil
			}
			rec := store.Setting{Value: v, UpdateTime: store.NowRFC3339()}
			raw, _ := json.Marshal(rec)
			return b.Put([]byte(key), raw)
		})
	}
	seed("GOSOPDS_FB2TOEPUB")
	seed("GOSOPDS_FB2TOMOBI")
}

func ApplyConfigOverrides(cfg *config.Config, st *store.Store) {
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		for _, d := range settings.Registry {
			if !d.Restart {
				continue
			}
			v, ok := bucketSettingGet(b, d.Key)
			if !ok || v == "" {
				continue
			}
			switch d.Key {
			case "GOSOPDS_ROOT_LIB":
				cfg.RootLib = v
			case "GOSOPDS_TEMP_DIR":
				cfg.TempDir = v
			case "GOSOPDS_BOOK_EXTENSIONS":
				cfg.BookExtensions = v
			case "GOSOPDS_INPX_ENABLE":
				cfg.InpxEnable = parseBoolSetting(d.Key, v, cfg.InpxEnable)
			case "GOSOPDS_INPX_SKIP_UNCHANGED":
				cfg.InpxSkip = parseBoolSetting(d.Key, v, cfg.InpxSkip)
			case "GOSOPDS_INPX_TEST_ZIP":
				cfg.InpxTestZip = parseBoolSetting(d.Key, v, cfg.InpxTestZip)
			case "GOSOPDS_INPX_TEST_FILES":
				cfg.InpxTestFiles = parseBoolSetting(d.Key, v, cfg.InpxTestFiles)
			case "GOSOPDS_COVER_CACHE_MB":
				if n, ok := parseIntSetting(v); ok && n > 0 {
					cfg.CoverCacheMB = n
				}
			case "GOSOPDS_COVER_EXTRACT_CONCURRENCY":
				if n, ok := parseIntSetting(v); ok && n > 0 {
					cfg.CoverExtractConc = n
				}
			case "GOSOPDS_SCAN_WORKERS":
				if n, ok := parseIntSetting(v); ok && n > 0 {
					cfg.ScanWorkers = n
				}
			case "GOSOPDS_COVER_THUMB_SIZE":
				if n, ok := parseIntSetting(v); ok && n >= 50 && n <= 4000 {
					cfg.CoverThumbSize = n
				}
			case "GOSOPDS_COVER_QUALITY":
				if n, ok := parseIntSetting(v); ok && n >= 1 && n <= 100 {
					cfg.CoverQuality = n
				}
			case "GOSOPDS_SCAN_SCHEDULED":
				cfg.ScanScheduled = parseBoolSetting(d.Key, v, cfg.ScanScheduled)
			case "GOSOPDS_SCAN_SHED_MIN":
				cfg.ScanShedMin = v
			case "GOSOPDS_SCAN_SHED_HOUR":
				cfg.ScanShedHour = v
			case "GOSOPDS_SCAN_SHED_DAY":
				cfg.ScanShedDay = v
			case "GOSOPDS_SCAN_SHED_DOW":
				cfg.ScanShedDow = v
			case "GOSOPDS_SCAN_START_DIRECTLY":
				cfg.ScanStartDirectly = parseBoolSetting(d.Key, v, cfg.ScanStartDirectly)
			case "GOSOPDS_SCAN_WATCH":
				cfg.ScanWatch = parseBoolSetting(d.Key, v, cfg.ScanWatch)
			case "GOSOPDS_SCAN_WATCH_INTERVAL":
				if n, ok := parseIntSetting(v); ok && n >= 5 {
					cfg.ScanWatchInterval = time.Duration(n) * time.Second
				}
			}
		}
		return nil
	})
}
