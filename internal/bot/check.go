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
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

func CheckConnection(ctx context.Context, st *store.Store, cfg config.Config) ConnectionCheck {
	s := loadBotSettings(st, cfg)
	viaProxy := s.proxy != ""
	client := newAPIClient(s.apiBase, s.token, s.proxy)
	cctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	if s.token == "" {
		return checkReachable(cctx, client, viaProxy)
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, client.endpoint("getMe"), strings.NewReader(""))
	if err != nil {
		return ConnectionCheck{Message: failMessage(viaProxy), Error: redactToken(err.Error(), s.token)}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var user tgUser
	if err := client.do(req, &user); err != nil {
		return ConnectionCheck{Message: failMessage(viaProxy), Error: err.Error()}
	}
	return ConnectionCheck{OK: true, Message: okMessage(viaProxy)}
}

func checkReachable(ctx context.Context, client *apiClient, viaProxy bool) ConnectionCheck {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, client.base+"/", nil)
	if err != nil {
		return ConnectionCheck{Message: failMessage(viaProxy), Error: err.Error()}
	}
	resp, err := client.http.Do(req)
	if err != nil {
		return ConnectionCheck{Message: failMessage(viaProxy), Error: client.redactErr(err).Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return ConnectionCheck{OK: true, Message: okMessage(viaProxy)}
}

// okMessage и failMessage — короткий вердикт для вкладки «Прокси»:
// без упоминания токена и без @username бота.
func okMessage(viaProxy bool) string {
	if viaProxy {
		return "Прокси работает"
	}
	return "Соединение с Telegram работает (прокси не задан)"
}

func failMessage(viaProxy bool) string {
	if viaProxy {
		return "Прокси не работает"
	}
	return "Соединение с Telegram не работает"
}
