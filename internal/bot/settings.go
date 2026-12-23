package bot

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

const (
	defaultMaxSearchResults = 10
	defaultBooksPerPage     = 10
	defaultMaxFileSize      = int64(52428800)
	defaultMaxAnnotation    = 300
	// Верхний предел booksPerPage и maxSearchResults: размер inline-клавиатуры
	// остаётся разумным. Telegram принимает тысячи кнопок (эмпирически проверено
	// до 2000 на локальном и облачном Bot API серверах), но клавиатура такого
	// размера неудобна на смартфоне.
	maxListLimit = 50
)

type botSettings struct {
	enabled          bool
	token            string
	apiBase          string
	proxy            string
	allowedUsers     map[int64]bool
	maxSearchResults int
	booksPerPage     int
	maxFileSize      int64
	maxAnnotation    int
}

func parseAllowedUsers(v string) map[int64]bool {
	out := map[int64]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			out[id] = true
		}
	}
	return out
}

func settingOr(get func(string) string, key, def string) string {
	if v := get(key); v != "" {
		return v
	}
	return def
}

func intOr(get func(string) string, key string, def int) int {
	if v := get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func int64Or(get func(string) string, key string, def int64) int64 {
	if v := get(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func boolOr(get func(string) string, key string, def bool) bool {
	v := get(key)
	if v == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func loadBotSettings(st *store.Store, cfg config.Config) botSettings {
	get := func(key string) string {
		var out string
		st.View(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte("settings"))
			if b == nil {
				return nil
			}
			v := b.Get([]byte(key))
			if v == nil {
				return nil
			}
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				out = rec.Value
			} else {
				out = string(v)
			}
			return nil
		})
		return out
	}
	token := settingOr(get, "GOSOPDS_TELEBOT_API_TOKEN", cfg.TelebotToken)
	if token == "" {
		token = os.Getenv("GOSOPDS_TELEBOT_API_TOKEN")
	}
	apiBase := settingOr(get, "GOSOPDS_TELEBOT_API_BASE", cfg.TelebotAPIBase)
	if apiBase == "" {
		apiBase = "https://api.telegram.org"
	}
	allowed := settingOr(get, "GOSOPDS_TELEBOT_ALLOWED_USERS", cfg.TelebotAllowedUsers)
	proxy := settingOr(get, "GOSOPDS_PROXY", cfg.Proxy)
	return botSettings{
		enabled:          boolOr(get, "GOSOPDS_TELEBOT_ENABLE", cfg.TelebotEnable),
		token:            token,
		apiBase:          apiBase,
		proxy:            proxy,
		allowedUsers:     parseAllowedUsers(allowed),
		maxSearchResults: intOr(get, "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", cfg.TelebotMaxSearchResults),
		booksPerPage:     intOr(get, "GOSOPDS_TELEBOT_BOOKSPERPAGE", cfg.TelebotBooksPerPage),
		maxFileSize:      int64Or(get, "GOSOPDS_TELEBOT_MAXFILESIZE", cfg.TelebotMaxFileSize),
		maxAnnotation:    intOr(get, "GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH", cfg.TelebotMaxAnnotationChars),
	}
}

func (b botSettings) allowed(userID int64) bool {
	if len(b.allowedUsers) == 0 {
		return true
	}
	return b.allowedUsers[userID]
}

func (s botSettings) clampDefaults() botSettings {
	if s.maxSearchResults <= 0 {
		s.maxSearchResults = defaultMaxSearchResults
	}
	if s.maxSearchResults > maxListLimit {
		s.maxSearchResults = maxListLimit
	}
	if s.booksPerPage <= 0 {
		s.booksPerPage = defaultBooksPerPage
	}
	if s.booksPerPage > maxListLimit {
		s.booksPerPage = maxListLimit
	}
	if s.maxFileSize <= 0 {
		s.maxFileSize = defaultMaxFileSize
	}
	if s.maxAnnotation <= 0 {
		s.maxAnnotation = defaultMaxAnnotation
	}
	return s
}
