package torrent

import (
	"encoding/json"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

// DefaultMagnet — раздача «Библиотека Flibusta (только FB2)» на booktracker.org
// (https://booktracker.org/viewtopic.php?t=46979). Используется как значение
// GOSOPDS_TORRENT_MAGNET по умолчанию; при обнаружении обновления раздачи
// поллер internal/booktracker заменяет его на новый magnet.
const DefaultMagnet = "magnet:?xt=urn:btih:3e97813a45bf53c8dbd174e51937de5a62569797&tr=http%3A%2F%2Fbt.booktracker.work%2Fann%3Fmagnet"

// SeedDefaultMagnet записывает DefaultMagnet в настройку GOSOPDS_TORRENT_MAGNET,
// если ключ ещё не задан (существующее значение, включая пустое, не трогает).
func SeedDefaultMagnet(st *store.Store) error {
	rec := store.Setting{Value: DefaultMagnet, UpdateTime: store.NowRFC3339()}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		if b.Get([]byte("GOSOPDS_TORRENT_MAGNET")) != nil {
			return nil
		}
		return b.Put([]byte("GOSOPDS_TORRENT_MAGNET"), raw)
	})
}
