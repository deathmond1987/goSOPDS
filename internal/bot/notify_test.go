package bot

import (
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func sendMessageCalls(f *fakeTelegram) []apiCall {
	var out []apiCall
	for _, c := range f.snapshot() {
		if c.Method == "sendMessage" {
			out = append(out, c)
		}
	}
	return out
}

func TestNotifyAllowedUsers(t *testing.T) {
	f := newFakeTelegram(t)
	st, cfg := seedStore(t, nil)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	setSetting(t, st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "222,111")

	errs := Notify(st, cfg, "привет")
	if len(errs) != 0 {
		t.Fatalf("notify errors: %v", errs)
	}
	calls := sendMessageCalls(f)
	if len(calls) != 2 {
		t.Fatalf("sendMessage calls = %d, want 2", len(calls))
	}
	if calls[0].Params["chat_id"] != "111" || calls[1].Params["chat_id"] != "222" {
		t.Errorf("recipients = %s, %s; want 111, 222", calls[0].Params["chat_id"], calls[1].Params["chat_id"])
	}
	if calls[0].Params["text"] != "привет" {
		t.Errorf("text = %q", calls[0].Params["text"])
	}
}

func TestNotifyRecordedChats(t *testing.T) {
	f := newFakeTelegram(t)
	st, cfg := seedStore(t, nil)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	recordChat(st, 333, 333)
	recordChat(st, 0, 1)

	errs := Notify(st, cfg, "уведомление")
	if len(errs) != 0 {
		t.Fatalf("notify errors: %v", errs)
	}
	calls := sendMessageCalls(f)
	if len(calls) != 1 || calls[0].Params["chat_id"] != "333" {
		t.Fatalf("calls = %+v, want single chat 333", calls)
	}
}

func TestNotifyNoToken(t *testing.T) {
	st, cfg := seedStore(t, nil)
	errs := Notify(st, cfg, "текст")
	if len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
}

func TestNotifyNoRecipients(t *testing.T) {
	f := newFakeTelegram(t)
	st, cfg := seedStore(t, nil)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)

	errs := Notify(st, cfg, "текст")
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want one error about recipients", errs)
	}
	if len(sendMessageCalls(f)) != 0 {
		t.Fatal("no messages must be sent")
	}
}

func TestNotifySkipsWhenBotDisabled(t *testing.T) {
	f := newFakeTelegram(t)
	st, cfg := seedStore(t, nil)
	cfg.TelebotEnable = false
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	setSetting(t, st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "111")

	errs := Notify(st, cfg, "текст")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "выключен") {
		t.Fatalf("errs = %v, want a single error about the bot being disabled", errs)
	}
	if len(sendMessageCalls(f)) != 0 {
		t.Fatal("no messages must be sent while the bot is disabled")
	}
}

func TestNotifySkipsWhenDisabledInSettings(t *testing.T) {
	f := newFakeTelegram(t)
	st, cfg := seedStore(t, nil)
	setSetting(t, st, "GOSOPDS_TELEBOT_ENABLE", "false")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	setSetting(t, st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "111")

	errs := Notify(st, cfg, "текст")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "выключен") {
		t.Fatalf("errs = %v, want a single error about the bot being disabled", errs)
	}
	if len(sendMessageCalls(f)) != 0 {
		t.Fatal("no messages must be sent when the setting disables the bot")
	}
}

func TestRecordChatPersists(t *testing.T) {
	st, _ := seedStore(t, nil)
	recordChat(st, 42, 42)
	var val string
	_ = st.View(func(tx *bolt.Tx) error {
		v := tx.Bucket([]byte("tgchats")).Get([]byte("42"))
		if v != nil {
			val = string(v)
		}
		return nil
	})
	if val != "42" {
		t.Fatalf("tgchats[42] = %q, want 42", val)
	}
}
