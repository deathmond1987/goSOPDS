package rutracker

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const (
	fetchTimeout = 30 * time.Second
	maxBodySize  = 8 << 20
)

// fetchTopic скачивает HTML темы. Кука bb_data берётся из ручной настройки или
// сессии; при 403/редиректе на login.php выполняется вход по логину/паролю и
// повтор один раз. О событиях авторизации отправляет уведомления.
func (w *Watcher) fetchTopic(ctx context.Context, s Settings, topicURL, topicID string) (string, error) {
	client := w.newClient(s.Proxy, nil)
	cookie := strings.TrimSpace(s.Cookie)
	if cookie == "" {
		cookie = w.sessionCookie()
	}
	body, err := getHTML(ctx, client, topicURL, cookie)
	if err == nil {
		return body, nil
	}
	if s.Username == "" || s.Password == "" {
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — нужен вход, но логин/пароль не заданы (%v). Укажите GOSOPDS_RUTRACKER_USERNAME/PASSWORD или куку bb_data", topicID, err))
		return "", fmt.Errorf("rutracker: %w (нужны логин/пароль или кука bb_data)", err)
	}
	w.log.Info("rutracker: требуется авторизация, выполняю вход по логину/паролю", "topic_id", topicID)
	w.notify(s, fmt.Sprintf("rutracker: тема t=%s — сессия недействительна, выполняю повторный вход по логину/паролю", topicID))
	cookieVal, err := w.login(ctx, s)
	if err != nil {
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — повторный вход не выполнен: %v. Проверьте логин/пароль (возможна капча)", topicID, err))
		return "", err
	}
	w.mu.Lock()
	w.cookie = cookieVal
	w.mu.Unlock()
	w.notify(s, fmt.Sprintf("rutracker: тема t=%s — повторный вход выполнен, кука bb_data обновлена", topicID))
	body, err = getHTML(ctx, client, topicURL, cookieVal)
	if err != nil {
		return "", fmt.Errorf("rutracker: %w", err)
	}
	return body, nil
}

func getHTML(ctx context.Context, client *http.Client, topicURL, cookie string) (string, error) {
	data, err := getFile(ctx, client, topicURL, cookie)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func getFile(ctx context.Context, client *http.Client, rawURL, cookie string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) gosopds-rutracker-watcher")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/x-bittorrent,*/*")
	if cookie != "" {
		req.Header.Set("Cookie", cookieName+"="+cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("rutracker: 403 Forbidden — нужна авторизация (обнови логин/пароль или bb_data)")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rutracker: unexpected status %d", resp.StatusCode)
	}
	if loc := resp.Request.URL.String(); strings.Contains(loc, "login.php") {
		return nil, fmt.Errorf("rutracker: редирект на страницу входа — кука недействительна")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize))
	if err != nil {
		return nil, err
	}
	return body, nil
}

// fetchFile скачивает файл ( .torrent) с авторизацией и повтором при 403.
func (w *Watcher) fetchFile(ctx context.Context, s Settings, fileURL string) ([]byte, error) {
	client := w.newClient(s.Proxy, nil)
	cookie := strings.TrimSpace(s.Cookie)
	if cookie == "" {
		cookie = w.sessionCookie()
	}
	data, err := getFile(ctx, client, fileURL, cookie)
	if err == nil {
		return data, nil
	}
	if s.Username == "" || s.Password == "" {
		return nil, fmt.Errorf("rutracker: %w (нужны логин/пароль или кука bb_data)", err)
	}
	jar, err := w.login(ctx, s)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.cookie = jar
	w.mu.Unlock()
	data, err = getFile(ctx, client, fileURL, jar)
	if err != nil {
		return nil, fmt.Errorf("rutracker: %w", err)
	}
	return data, nil
}

// login выполняет POST login.php и возвращает значение куки bb_data.
// Кука снимается через cookiejar, т.к. приходит в Set-Cookie 302-ответа.
func (w *Watcher) login(ctx context.Context, s Settings) (string, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	client := w.newClient(s.Proxy, jar)
	form := url.Values{}
	form.Set("username", s.Username)
	form.Set("password", s.Password)
	endpoint := loginEndpoint(s)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) gosopds-rutracker-watcher")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("rutracker: вход не выполнен: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if strings.Contains(finalURL, "login.php") || strings.Contains(finalURL, "logged_out") {
		return "", fmt.Errorf("rutracker: вход не выполнен — проверь логин/пароль (возможна капча)")
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	for _, c := range jar.Cookies(u) {
		if c.Name == cookieName && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", fmt.Errorf("rutracker: вход не выполнен — кука bb_data не получена")
}

func loginEndpoint(s Settings) string {
	if u, err := url.Parse(s.URL); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host + "/forum/login.php"
	}
	return defaultBase + "/forum/login.php"
}

func (w *Watcher) newClient(proxyURL string, jar http.CookieJar) *http.Client {
	transport := &http.Transport{}
	if u, err := parseProxyURL(proxyURL); err != nil {
		w.log.Warn("rutracker: недопустимый прокси, иду напрямую", "proxy", proxyURL, "error", err)
	} else if u != nil {
		applyProxy(transport, u)
	}
	return &http.Client{
		Timeout:   fetchTimeout,
		Transport: transport,
		Jar:       jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}
