package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type settingDef struct {
	Key     string `json:"key"`
	Default string `json:"default"`
	Type    string `json:"type"`
	Desc    string `json:"desc"`
	Restart bool   `json:"restart"`
	Secret  bool   `json:"secret"`
}

var settingRegistry = []settingDef{
	{Key: "GOSOPDS_TITLE", Default: "HomeLib", Type: "string", Desc: "Заголовок UI и OPDS-фидов"},
	{Key: "GOSOPDS_SUBTITLE", Default: "Домашняя библиотека Version " + appVersion + ".", Type: "string", Desc: "Подзаголовок OPDS-фидов"},
	{Key: "GOSOPDS_ICON", Default: "/static/images/favicon.ico", Type: "string", Desc: "Иконка OPDS-фидов"},
	{Key: "GOSOPDS_MAXITEMS", Default: "60", Type: "int", Desc: "Записей на страницу OPDS-фидов"},
	{Key: "GOSOPDS_SPLITITEMS", Default: "300", Type: "int", Desc: "Порог разбиения фасетов OPDS"},
	{Key: "GOSOPDS_DOUBLES_HIDE", Default: "true", Type: "bool", Desc: "Скрывать дубликаты в списках книг"},
	{Key: "GOSOPDS_TITLE_AS_FILENAME", Default: "true", Type: "bool", Desc: "Имя файла при скачивании из заголовка (транслит)"},
	{Key: "GOSOPDS_FB2TOEPUB", Default: "", Type: "string", Desc: "Путь к конвертеру FB2 в EPUB (пусто — выключено)"},
	{Key: "GOSOPDS_FB2TOMOBI", Default: "", Type: "string", Desc: "Путь к конвертеру FB2 в MOBI (пусто — выключено)"},
	{Key: "GOSOPDS_ALPHABET_MENU", Default: "true", Type: "bool", Desc: "Алфавитное меню (скрипты) в OPDS"},
	{Key: "GOSOPDS_AUTH", Default: "true", Type: "bool", Desc: "Аутентификация: Basic Auth для OPDS, bookshelf по сессии"},
	{Key: "GOSOPDS_ROOT_LIB", Default: "/library", Type: "string", Desc: "Корень библиотеки", Restart: true},
	{Key: "GOSOPDS_TEMP_DIR", Default: "", Type: "string", Desc: "Каталог временных файлов (пусто — системный)", Restart: true},
	{Key: "GOSOPDS_BOOK_EXTENSIONS", Default: ".pdf .djvu .fb2 .epub .mobi", Type: "string", Desc: "Книжные расширения", Restart: true},
	{Key: "GOSOPDS_INPX_ENABLE", Default: "true", Type: "bool", Desc: "Импорт INPX", Restart: true},
	{Key: "GOSOPDS_INPX_SKIP_UNCHANGED", Default: "true", Type: "bool", Desc: "Пропускать неизменённые .inpx", Restart: true},
	{Key: "GOSOPDS_INPX_TEST_ZIP", Default: "false", Type: "bool", Desc: "Тест архивов при импорте", Restart: true},
	{Key: "GOSOPDS_INPX_TEST_FILES", Default: "false", Type: "bool", Desc: "Тест файлов при импорте", Restart: true},
	{Key: "GOSOPDS_COVER_CACHE_MB", Default: "512", Type: "int", Desc: "Лимит файлового кэша обложек, МБ", Restart: true},
	{Key: "GOSOPDS_COVER_EXTRACT_CONCURRENCY", Default: "3", Type: "int", Desc: "Параллельное извлечение обложек", Restart: true},
	{Key: "GOSOPDS_SCAN_WORKERS", Default: "0", Type: "int", Desc: "Потоки скана (0 — число CPU)", Restart: true},
	{Key: "GOSOPDS_COVER_THUMB_SIZE", Default: "300", Type: "int", Desc: "Сторона превью обложки, px", Restart: true},
	{Key: "GOSOPDS_COVER_QUALITY", Default: "75", Type: "int", Desc: "Качество JPEG превью (1–100)", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_MIN", Default: "0", Type: "string", Desc: "Cron-минута планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_HOUR", Default: "03", Type: "string", Desc: "Cron-час планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_DAY", Default: "10", Type: "string", Desc: "Cron-день месяца планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_DOW", Default: "*", Type: "string", Desc: "Cron-день недели планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_START_DIRECTLY", Default: "true", Type: "bool", Desc: "Разовый скан при старте serve", Restart: true},
	{Key: "GOSOPDS_SCAN_WATCH", Default: "true", Type: "bool", Desc: "Фоновый мониторинг новых/изменённых .inpx", Restart: true},
	{Key: "GOSOPDS_SCAN_WATCH_INTERVAL", Default: "60", Type: "int", Desc: "Интервал проверки новых .inpx, секунд (мин 5)", Restart: true},
	{Key: "GOSOPDS_TELEBOT_ENABLE", Default: "true", Type: "bool", Desc: "Запускать Telegram-бота в процессе serve"},
	{Key: "GOSOPDS_TELEBOT_API_TOKEN", Default: "", Type: "string", Secret: true, Desc: "Токен Telegram-бота (пусто — бот ждёт токен и не отвечает)"},
	{Key: "GOSOPDS_TELEBOT_API_BASE", Default: "https://api.telegram.org", Type: "string", Desc: "База Telegram Bot API"},
	{Key: "GOSOPDS_PROXY", Default: "", Type: "string", Desc: "Общий прокси: telegram-бот и торрент (DHT и uTP — только socks5): http://, https://, socks5://, socks5h:// [user:pass@]host[:port]", Secret: true},
	{Key: "GOSOPDS_TELEBOT_ALLOWED_USERS", Default: "", Type: "string", Desc: "ID пользователей через запятую (пусто — доступ всем)"},
	{Key: "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", Default: "10", Type: "int", Desc: "Книг на тип совпадения в выдаче бота"},
	{Key: "GOSOPDS_TELEBOT_BOOKSPERPAGE", Default: "10", Type: "int", Desc: "Книг на страницу выдачи бота"},
	{Key: "GOSOPDS_TELEBOT_MAXFILESIZE", Default: "52428800", Type: "int", Desc: "Максимальный размер отправляемого файла, байт"},
	{Key: "GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH", Default: "300", Type: "int", Desc: "Длина аннотации в карточке книги бота"},
	{Key: "GOSOPDS_TORRENT_MAGNET", Default: "", Type: "string", Desc: "Magnet-ссылка раздачи: при сохранении начинаются верификация и докачка недостающего"},
	{Key: "GOSOPDS_TORRENT_TORRENT", Default: "", Type: "string", Desc: "Путь к .torrent-файлу внутри контейнера (альтернатива магниту)"},
	{Key: "GOSOPDS_TORRENT_PRUNE", Default: "true", Type: "bool", Desc: "Удалять из библиотеки файлы, пропавшие из торрента"},
	{Key: "GOSOPDS_TORRENT_DIR", Default: "", Type: "string", Desc: "Каталог дельта-загрузки (пусто — <DataDir>/torrent-staging)"},
	{Key: "GOSOPDS_RUTRACKER_ENABLE", Default: "false", Type: "bool", Desc: "Фоновый опрос темы rutracker в процессе serve"},
	{Key: "GOSOPDS_RUTRACKER_URL", Default: "", Type: "string", Desc: "URL темы rutracker (или номер темы, например 5462398)"},
	{Key: "GOSOPDS_RUTRACKER_USERNAME", Default: "", Type: "string", Desc: "Логин rutracker: бэкенд сам входит и получает куку bb_data"},
	{Key: "GOSOPDS_RUTRACKER_PASSWORD", Default: "", Type: "string", Secret: true, Desc: "Пароль rutracker"},
	{Key: "GOSOPDS_RUTRACKER_COOKIE", Default: "", Type: "string", Secret: true, Desc: "Ручная кука bb_data (приоритет над логином/паролем)"},
	{Key: "GOSOPDS_RUTRACKER_INTERVAL", Default: "300", Type: "int", Desc: "Интервал опроса темы, секунд (мин 60)"},
	{Key: "GOSOPDS_RUTRACKER_AUTOAPPLY", Default: "true", Type: "bool", Desc: "Автоматически применять новый magnet в GOSOPDS_TORRENT_MAGNET (дельта-докачка)"},
	{Key: "GOSOPDS_RUTRACKER_TORRENT", Default: "true", Type: "bool", Desc: "Скачивать .torrent из темы и использовать его (приоритет над magnet)"},
	{Key: "GOSOPDS_RUTRACKER_NOTIFY", Default: "true", Type: "bool", Desc: "Отправлять уведомления в Telegram: повторный вход rutracker и обнаружение обновления раздачи"},
}

func settingDefByKey(key string) (settingDef, bool) {
	for _, d := range settingRegistry {
		if d.Key == key {
			return d, true
		}
	}
	return settingDef{}, false
}

var errBadValue = errors.New("invalid value")

type adminSettingItem struct {
	settingDef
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

func validateSettingValue(d settingDef, value string) (string, error) {
	switch d.Type {
	case "int":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_COVER_QUALITY" && (n < 1 || n > 100) {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_COVER_THUMB_SIZE" && (n < 50 || n > 4000) {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_COVER_CACHE_MB" && n <= 0 {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_COVER_EXTRACT_CONCURRENCY" && n <= 0 {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_SCAN_WATCH_INTERVAL" && n < 5 {
			return "", errBadValue
		}
		if (d.Key == "GOSOPDS_MAXITEMS" || d.Key == "GOSOPDS_SPLITITEMS") && n <= 0 {
			return "", errBadValue
		}
		if d.Key == "GOSOPDS_RUTRACKER_INTERVAL" && n < 60 {
			return "", errBadValue
		}
		if n < 0 {
			return "", errBadValue
		}
		return strconv.Itoa(n), nil
	case "bool":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "1", "yes", "on":
			return "true", nil
		case "false", "0", "no", "off":
			return "false", nil
		}
		return "", errBadValue
	default:
		return value, nil
	}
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
	items := make([]adminSettingItem, 0, len(settingRegistry))
	_ = s.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		for _, d := range settingRegistry {
			it := adminSettingItem{settingDef: d, Value: d.Default}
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
	d, ok := settingDefByKey(req.Key)
	if !ok {
		writeErr(w, http.StatusBadRequest, "unknown setting key")
		return
	}
	if d.Secret && strings.TrimSpace(req.Value) == "" {
		writeErr(w, http.StatusBadRequest, "secret value must not be empty: use reset to clear "+d.Key)
		return
	}
	value, err := validateSettingValue(d, req.Value)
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
	if _, ok := settingDefByKey(key); !ok {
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

func parseBoolSetting(v string, def bool) bool {
	b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(v)))
	if err != nil {
		return def
	}
	return b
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
		for _, d := range settingRegistry {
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
				cfg.InpxEnable = parseBoolSetting(v, cfg.InpxEnable)
			case "GOSOPDS_INPX_SKIP_UNCHANGED":
				cfg.InpxSkip = parseBoolSetting(v, cfg.InpxSkip)
			case "GOSOPDS_INPX_TEST_ZIP":
				cfg.InpxTestZip = parseBoolSetting(v, cfg.InpxTestZip)
			case "GOSOPDS_INPX_TEST_FILES":
				cfg.InpxTestFiles = parseBoolSetting(v, cfg.InpxTestFiles)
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
			case "GOSOPDS_SCAN_SHED_MIN":
				cfg.ScanShedMin = v
			case "GOSOPDS_SCAN_SHED_HOUR":
				cfg.ScanShedHour = v
			case "GOSOPDS_SCAN_SHED_DAY":
				cfg.ScanShedDay = v
			case "GOSOPDS_SCAN_SHED_DOW":
				cfg.ScanShedDow = v
			case "GOSOPDS_SCAN_START_DIRECTLY":
				cfg.ScanStartDirectly = parseBoolSetting(v, cfg.ScanStartDirectly)
			case "GOSOPDS_SCAN_WATCH":
				cfg.ScanWatch = parseBoolSetting(v, cfg.ScanWatch)
			case "GOSOPDS_SCAN_WATCH_INTERVAL":
				if n, ok := parseIntSetting(v); ok && n >= 5 {
					cfg.ScanWatchInterval = time.Duration(n) * time.Second
				}
			}
		}
		return nil
	})
}
