package util

import (
	"encoding/json"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func settingValue(t *testing.T, st *store.Store, key string) string {
	t.Helper()
	var out string
	err := st.View(func(tx *bolt.Tx) error {
		v := tx.Bucket([]byte("settings")).Get([]byte(key))
		if v == nil {
			return nil
		}
		var rec store.Setting
		if json.Unmarshal(v, &rec) == nil {
			out = rec.Value
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetconfRejectsUnknownKey(t *testing.T) {
	st := testStore(t)
	if err := setconf(st, "GOSOPDS_NOT_A_SETTING", "1"); err == nil {
		t.Fatal("unknown key must be rejected")
	}
	if v := settingValue(t, st, "GOSOPDS_NOT_A_SETTING"); v != "" {
		t.Fatalf("value = %q, want nothing stored", v)
	}
}

func TestSetconfCanonicalizesBool(t *testing.T) {
	st := testStore(t)
	cases := []struct{ in, want string }{
		{"0", "false"},
		{"off", "false"},
		{"no", "false"},
		{"FALSE ", "false"},
		{"1", "true"},
		{"on", "true"},
		{"yes", "true"},
		{" true", "true"},
	}
	for _, c := range cases {
		if err := setconf(st, "GOSOPDS_TORRENT_PRUNE", c.in); err != nil {
			t.Fatalf("setconf(%q): %v", c.in, err)
		}
		if got := settingValue(t, st, "GOSOPDS_TORRENT_PRUNE"); got != c.want {
			t.Fatalf("setconf(%q) stored %q, want %q", c.in, got, c.want)
		}
	}
	if err := setconf(st, "GOSOPDS_TORRENT_PRUNE", "maybe"); err == nil {
		t.Fatal("garbage bool must be rejected")
	}
	if got := settingValue(t, st, "GOSOPDS_TORRENT_PRUNE"); got != "true" {
		t.Fatalf("rejected value overwrote the stored one: %q", got)
	}
}

func TestSetconfValidatesInt(t *testing.T) {
	st := testStore(t)
	if err := setconf(st, "GOSOPDS_MAXITEMS", " 25 "); err != nil {
		t.Fatalf("setconf int: %v", err)
	}
	if got := settingValue(t, st, "GOSOPDS_MAXITEMS"); got != "25" {
		t.Fatalf("value = %q, want 25", got)
	}
	if err := setconf(st, "GOSOPDS_MAXITEMS", "abc"); err == nil {
		t.Fatal("non-numeric int must be rejected")
	}
	if err := setconf(st, "GOSOPDS_COVER_QUALITY", "500"); err == nil {
		t.Fatal("out-of-range int must be rejected")
	}
}
