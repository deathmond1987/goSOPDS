package web

import (
	"encoding/json"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const appVersion = "0.2.0-dev"

type webSettings struct {
	title         string
	subtitle      string
	maxItems      int
	splitItems    int
	doublesHide   bool
	fb2toepubPath string
	fb2tomobiPath string
}

func loadWebSettings(st *store.Store) webSettings {
	s := webSettings{
		title: "HomeLib", subtitle: "Домашняя библиотека Version " + appVersion + ".",
		maxItems: 60, splitItems: 300, doublesHide: true,
	}
	str := func(k string, dst *string) {
		if v, ok := settingValue(st, k); ok && v != "" {
			*dst = v
		}
	}
	num := func(k string, dst *int) {
		if v, ok := settingValue(st, k); ok && v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				*dst = n
			}
		}
	}
	boolean := func(k string, dst *bool) {
		if v, ok := settingValue(st, k); ok && v != "" {
			*dst = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
		}
	}
	str("GOSOPDS_TITLE", &s.title)
	str("GOSOPDS_SUBTITLE", &s.subtitle)
	num("GOSOPDS_MAXITEMS", &s.maxItems)
	num("GOSOPDS_SPLITITEMS", &s.splitItems)
	boolean("GOSOPDS_DOUBLES_HIDE", &s.doublesHide)
	str("GOSOPDS_FB2TOEPUB", &s.fb2toepubPath)
	str("GOSOPDS_FB2TOMOBI", &s.fb2tomobiPath)
	return s
}

func settingValue(st *store.Store, key string) (string, bool) {
	var out string
	found := false
	_ = st.View(func(tx *bolt.Tx) error {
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
		found = true
		return nil
	})
	return out, found
}

type scriptEntry struct {
	Code int    `json:"code"`
	Name string `json:"name"`
}

var scriptMenu = []scriptEntry{
	{1, "Кириллица"},
	{2, "Латиница"},
	{3, "Цифры"},
	{9, "Другие"},
	{0, "Показать все"},
}

var nozipFormats = []string{"epub", "mobi"}
