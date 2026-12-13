package bot

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

// recordChat сохраняет чат, из которого пришло обновление, чтобы
// фоновые уведомления знали адресатов.
func recordChat(st *store.Store, chatID, userID int64) {
	if chatID == 0 {
		return
	}
	_ = st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tgchats"))
		if b == nil {
			return nil
		}
		return b.Put([]byte(strconv.FormatInt(chatID, 10)), []byte(strconv.FormatInt(userID, 10)))
	})
}

// notifyChats определяет адресатов: явно разрешённые пользователи
// (GOSOPDS_TELEBOT_ALLOWED_USERS), иначе — все известные чаты бота.
func notifyChats(st *store.Store, bs botSettings) []int64 {
	if len(bs.allowedUsers) > 0 {
		out := make([]int64, 0, len(bs.allowedUsers))
		for id := range bs.allowedUsers {
			out = append(out, id)
		}
		slices.Sort(out)
		return out
	}
	var out []int64
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tgchats"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, _ []byte) error {
			if id, err := strconv.ParseInt(string(k), 10, 64); err == nil {
				out = append(out, id)
			}
			return nil
		})
	})
	slices.Sort(out)
	return out
}

// Notify отправляет текстовое сообщение в Telegram и возвращает ошибки
// отправки (пустой список — успех). Требует включённого бота и заданный токен.
func Notify(st *store.Store, cfg config.Config, text string) []error {
	bs := loadBotSettings(st, cfg).clampDefaults()
	if !bs.enabled {
		return []error{errors.New("telegram: бот выключен (GOSOPDS_TELEBOT_ENABLE)")}
	}
	if bs.token == "" {
		return []error{errors.New("telegram: токен не задан (GOSOPDS_TELEBOT_API_TOKEN)")}
	}
	chats := notifyChats(st, bs)
	if len(chats) == 0 {
		return []error{errors.New("telegram: нет адресатов — пользователь должен написать боту, либо задайте GOSOPDS_TELEBOT_ALLOWED_USERS")}
	}
	api := newAPIClient(bs.apiBase, bs.token, bs.proxy)
	var errs []error
	for _, id := range chats {
		if _, err := api.sendMessage(id, text, false, nil); err != nil {
			errs = append(errs, fmt.Errorf("chat %d: %w", id, err))
		}
	}
	return errs
}
