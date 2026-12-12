package bot

import (
	"context"
	"net/http"
	"strings"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type ConnectionCheck struct {
	OK       bool   `json:"ok"`
	Username string `json:"username,omitempty"`
	Error    string `json:"error,omitempty"`
}

func CheckConnection(ctx context.Context, st *store.Store, cfg config.Config) ConnectionCheck {
	s := loadBotSettings(st, cfg)
	if s.token == "" {
		return ConnectionCheck{Error: "GOSOPDS_TELEBOT_API_TOKEN is not configured"}
	}
	client := newAPIClient(s.apiBase, s.token, s.proxy)
	cctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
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
