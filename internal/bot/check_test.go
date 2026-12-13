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
	if res.Username != "" {
		t.Errorf("username = %q, want empty without token", res.Username)
	}
	if res.Message == "" {
		t.Error("message is empty, want probe explanation")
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
	if !strings.Contains(res.Message, "через прокси") {
		t.Errorf("message = %q, want proxy mention", res.Message)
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
	if !res.OK || res.Username != "testbot" {
		t.Fatalf("res = %+v, want ok with username testbot", res)
	}
}
