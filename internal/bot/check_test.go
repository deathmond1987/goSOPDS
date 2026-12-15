package bot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

func openCheckStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "check.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCheckConnectionNoTokenProbesBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"ok":false,"description":"Not Found"}`, http.StatusNotFound)
	}))
	defer srv.Close()
	st := openCheckStore(t)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", srv.URL)
	res := CheckConnection(context.Background(), st, config.Config{})
	if !res.OK {
		t.Fatalf("ok = false, error = %q, want probe success on any HTTP response", res.Error)
	}
	if res.Message == "" {
		t.Error("message is empty, want probe explanation")
	}
	if strings.Contains(res.Message, "Токен") {
		t.Errorf("message = %q, want no token mention", res.Message)
	}
}

func TestCheckConnectionNoTokenProxyFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	st := openCheckStore(t)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", srv.URL)
	setSetting(t, st, "GOSOPDS_PROXY", "socks5://127.0.0.1:1")
	res := CheckConnection(context.Background(), st, config.Config{})
	if res.OK {
		t.Fatal("ok = true, want failure through dead proxy")
	}
	if res.Error == "" {
		t.Error("error is empty, want failure text")
	}
	if res.Message != "Прокси не работает" {
		t.Errorf("message = %q, want proxy verdict", res.Message)
	}
}

func TestCheckConnectionNoTokenProxyMessage(t *testing.T) {
	hits := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hits <- r.Host:
		default:
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	st := openCheckStore(t)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", srv.URL)
	setSetting(t, st, "GOSOPDS_PROXY", "http://"+srv.Listener.Addr().String())
	res := CheckConnection(context.Background(), st, config.Config{})
	if !res.OK {
		t.Fatalf("ok = false, error = %q, want success through http proxy", res.Error)
	}
	if res.Message != "Прокси работает" {
		t.Errorf("message = %q, want %q", res.Message, "Прокси работает")
	}
	select {
	case <-hits:
	default:
		t.Error("proxy server got no request")
	}
}

func TestCheckConnectionWithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getMe") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"id":42,"username":"testbot"}}`)
	}))
	defer srv.Close()
	st := openCheckStore(t)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", srv.URL)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "tok")
	res := CheckConnection(context.Background(), st, config.Config{})
	if !res.OK {
		t.Fatalf("res = %+v, want ok", res)
	}
	if res.Message != "Соединение с Telegram работает (прокси не задан)" {
		t.Errorf("message = %q", res.Message)
	}
}

func TestCheckConnectionHidesTokenInError(t *testing.T) {
	st := openCheckStore(t)
	setSetting(t, st, "GOSOPDS_TELEBOT_API_BASE", "http://127.0.0.1:1")
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "s3cr3t-token")
	res := CheckConnection(context.Background(), st, config.Config{})
	if res.OK {
		t.Fatal("ok = true, want failure on dead endpoint")
	}
	if strings.Contains(res.Error, "s3cr3t-token") {
		t.Errorf("error leaks the token: %q", res.Error)
	}
	if !strings.Contains(res.Error, "***") {
		t.Errorf("error = %q, want a redacted token", res.Error)
	}
	if res.Message != "Соединение с Telegram не работает" {
		t.Errorf("message = %q", res.Message)
	}
}
