package torrent

import (
	"encoding/json"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func TestDefaultMagnetParses(t *testing.T) {
	m, err := ParseMagnet(DefaultMagnet)
	if err != nil {
		t.Fatalf("parse default magnet: %v", err)
	}
	if m.InfoHash != "3e97813a45bf53c8dbd174e51937de5a62569797" {
		t.Errorf("infohash = %q", m.InfoHash)
	}
	if len(m.Trackers) == 0 || m.Trackers[0] != "http://bt.booktracker.work/ann?magnet" {
		t.Errorf("trackers = %v", m.Trackers)
	}
}

func newSeedStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "seed.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func seedSettingGet(t *testing.T, st *store.Store, key string) string {
	t.Helper()
	var val string
	_ = st.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket([]byte("settings")).Get([]byte(key)); v != nil {
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				val = rec.Value
			}
		}
		return nil
	})
	return val
}

func TestSeedDefaultMagnet(t *testing.T) {
	st := newSeedStore(t)
	if err := SeedDefaultMagnet(st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if got := seedSettingGet(t, st, "GOSOPDS_TORRENT_MAGNET"); got != DefaultMagnet {
		t.Fatalf("seeded = %q", got)
	}
	if err := SeedDefaultMagnet(st); err != nil {
		t.Fatalf("repeat seed: %v", err)
	}
	if got := seedSettingGet(t, st, "GOSOPDS_TORRENT_MAGNET"); got != DefaultMagnet {
		t.Fatalf("repeat seed changed value: %q", got)
	}
}

func TestSeedDefaultMagnetKeepsExisting(t *testing.T) {
	st := newSeedStore(t)
	const custom = "magnet:?xt=urn:btih:11223344556677889900aabbccddeeff00112233"
	if err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: custom, UpdateTime: store.NowRFC3339()})
		return tx.Bucket([]byte("settings")).Put([]byte("GOSOPDS_TORRENT_MAGNET"), raw)
	}); err != nil {
		t.Fatalf("put custom: %v", err)
	}
	if err := SeedDefaultMagnet(st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if got := seedSettingGet(t, st, "GOSOPDS_TORRENT_MAGNET"); got != custom {
		t.Fatalf("seed overwrote custom value: %q", got)
	}
}
