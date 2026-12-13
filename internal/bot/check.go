package bot

import (
	"context"
	"io"
	"net/http"
	"strings"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type ConnectionCheck struct {
	OK       bool   `json:"ok"`
	Username string `json:"username,omitempty"`
	Message  string `json:"message,omitempty"`
	Error    string `json:"error,omitempty"`
}

func CheckConnection(ctx context.Context, st *store.Store, cfg config.Config) ConnectionCheck {
	s := loadBotSettings(st, cfg)
	client := newAPIClient(s.apiBase, s.token, s.proxy)
	cctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	if s.token == "" {
		return checkReachable(cctx, client, s.proxy != "")
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, client.endpoint("getMe"), strings.NewReader(""))
	if err != nil {
		return ConnectionCheck{Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var user tgUser
	if err := client.do(req, &user); err != nil {
		return ConnectionCheck{Error: err.Error()}
	}
	return ConnectionCheck{OK: true, Username: user.Username}
}

func checkReachable(ctx context.Context, client *apiClient, viaProxy bool) ConnectionCheck {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, client.base+"/", nil)
	if err != nil {
		return ConnectionCheck{Error: err.Error()}
	}
	resp, err := client.http.Do(req)
	if err != nil {
		return ConnectionCheck{Error: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	msg := "Токен не задан: соединение с " + client.base + " проверено напрямую"
	if viaProxy {
		msg = "Токен не задан: соединение через прокси проверено"
	}
	return ConnectionCheck{OK: true, Message: msg}
}
