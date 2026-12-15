package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"

	"gosopds/internal/logging"
)

const (
	apiTimeout        = 30 * time.Second
	apiConnectTimeout = 10 * time.Second
	pollInterval      = 300 * time.Millisecond
	pollLongTimeout   = 10
)

type apiClient struct {
	base  string
	token string
	http  *http.Client
}

type tgResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgMessage struct {
	MessageID int    `json:"message_id"`
	Chat      tgChat `json:"chat"`
	From      tgUser `json:"from"`
	Text      string `json:"text"`
}

type tgCallbackQuery struct {
	ID      string    `json:"id"`
	From    tgUser    `json:"from"`
	Message tgMessage `json:"message"`
	Data    string    `json:"data"`
}

type tgUpdate struct {
	UpdateID      int              `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

type inlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

func newAPIClient(base, token, proxyURL string) *apiClient {
	return newAPIClientLog(base, token, proxyURL, nil)
}

func newAPIClientLog(base, token, proxyURL string, log *slog.Logger) *apiClient {
	if log == nil {
		log = logging.Component("bot")
	}
	transport := &http.Transport{}
	transport.DialContext = (&net.Dialer{Timeout: apiConnectTimeout}).DialContext
	if u, err := parseProxyURL(proxyURL); err != nil {
		log.Warn("invalid proxy, connecting directly", "proxy", proxyURL, "error", err)
	} else if u != nil {
		applyProxy(transport, u, log)
	}
	return &apiClient{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http: &http.Client{
			Timeout:   apiTimeout,
			Transport: transport,
		},
	}
}

func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("proxy host is empty")
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), proxyDefaultPort(u.Scheme))
	}
	return u, nil
}

func proxyDefaultPort(scheme string) string {
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return "1080"
	}
}

func applyProxy(transport *http.Transport, u *url.URL, log *slog.Logger) {
	if u.Scheme != "socks5" {
		transport.Proxy = http.ProxyURL(u)
		return
	}
	var auth *proxy.Auth
	if u.User != nil {
		auth = &proxy.Auth{User: u.User.Username()}
		if pw, ok := u.User.Password(); ok {
			auth.Password = pw
		}
	}
	dialer, err := proxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: apiConnectTimeout})
	if err != nil {
		log.Warn("socks5 proxy failed, connecting directly", "host", u.Host, "error", err)
		return
	}
	cd, ok := dialer.(proxy.ContextDialer)
	if !ok {
		log.Warn("socks5 proxy: context dialer unavailable, connecting directly", "host", u.Host)
		return
	}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return cd.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := cd.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, fmt.Errorf("socks5 dial %s: %w", host, lastErr)
	}
}

func (c *apiClient) endpoint(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.base, c.token, method)
}

// redactErr прячет токен бота из текста ошибки: *url.Error содержит полный URL запроса,
// а в нём — токен из пути /bot<token>/<method>. Обёртка сохраняет Unwrap,
// поэтому errors.Is(err, context.DeadlineExceeded) продолжает работать.
func (c *apiClient) redactErr(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	return &url.Error{Op: ue.Op, URL: redactToken(ue.URL, c.token), Err: ue.Err}
}

func redactToken(s, token string) string {
	if token == "" || !strings.Contains(s, token) {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}

func (c *apiClient) do(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return c.redactErr(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var tr tgResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return fmt.Errorf("telegram api: bad response (http %d)", resp.StatusCode)
	}
	if !tr.OK {
		return fmt.Errorf("telegram api: %s", tr.Description)
	}
	if out != nil && len(tr.Result) > 0 {
		if err := json.Unmarshal(tr.Result, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *apiClient) postForm(method string, values url.Values, out any) error {
	req, err := http.NewRequest(http.MethodPost, c.endpoint(method), strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.do(req, out)
}

func (c *apiClient) postFile(method string, fields map[string]string, fileField, filename, contentType string, data []byte, out any) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return err
		}
	}
	part, err := mw.CreateFormFile(fileField, filename)
	if err != nil {
		return err
	}
	if _, err := part.Write(data); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.endpoint(method), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return c.do(req, out)
}

func (c *apiClient) getMe() (tgUser, error) {
	var out tgUser
	err := c.postForm("getMe", url.Values{}, &out)
	return out, err
}

func (c *apiClient) getUpdates(offset, timeout int) ([]tgUpdate, error) {
	var out []tgUpdate
	values := url.Values{}
	values.Set("offset", strconv.Itoa(offset))
	values.Set("timeout", strconv.Itoa(timeout))
	values.Set("allowed_updates", `["message","callback_query"]`)
	err := c.postForm("getUpdates", values, &out)
	return out, err
}

func (c *apiClient) sendMessage(chatID int64, text string, html bool, buttons [][]inlineButton) (int, error) {
	var out tgMessage
	values := url.Values{}
	values.Set("chat_id", strconv.FormatInt(chatID, 10))
	values.Set("text", text)
	if html {
		values.Set("parse_mode", "HTML")
	}
	if buttons != nil {
		raw, err := json.Marshal(map[string]any{"inline_keyboard": buttons})
		if err != nil {
			return 0, err
		}
		values.Set("reply_markup", string(raw))
	}
	if err := c.postForm("sendMessage", values, &out); err != nil {
		return 0, err
	}
	return out.MessageID, nil
}

func (c *apiClient) editMessageText(chatID int64, messageID int, text string, html bool, buttons [][]inlineButton) error {
	values := url.Values{}
	values.Set("chat_id", strconv.FormatInt(chatID, 10))
	values.Set("message_id", strconv.Itoa(messageID))
	values.Set("text", text)
	if html {
		values.Set("parse_mode", "HTML")
	}
	if buttons != nil {
		raw, err := json.Marshal(map[string]any{"inline_keyboard": buttons})
		if err != nil {
			return err
		}
		values.Set("reply_markup", string(raw))
	}
	return c.postForm("editMessageText", values, nil)
}

func (c *apiClient) deleteMessage(chatID int64, messageID int) error {
	values := url.Values{}
	values.Set("chat_id", strconv.FormatInt(chatID, 10))
	values.Set("message_id", strconv.Itoa(messageID))
	return c.postForm("deleteMessage", values, nil)
}

func (c *apiClient) answerCallbackQuery(id, text string) error {
	values := url.Values{}
	values.Set("callback_query_id", id)
	if text != "" {
		values.Set("text", text)
		values.Set("show_alert", "false")
	}
	return c.postForm("answerCallbackQuery", values, nil)
}

func (c *apiClient) sendDocument(chatID int64, filename, contentType string, data []byte) error {
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	return c.postFile("sendDocument", fields, "document", filename, contentType, data, nil)
}

func (c *apiClient) sendPhoto(chatID int64, caption string, html bool, contentType string, data []byte) error {
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if caption != "" {
		fields["caption"] = truncateCaption(caption)
	}
	if html {
		fields["parse_mode"] = "HTML"
	}
	return c.postFile("sendPhoto", fields, "photo", photoFileName(contentType), contentType, data, nil)
}

func photoFileName(contentType string) string {
	switch contentType {
	case "image/png":
		return "cover.png"
	case "image/webp":
		return "cover.webp"
	case "image/gif":
		return "cover.gif"
	default:
		return "cover.jpg"
	}
}

func truncateCaption(caption string) string {
	const limit = 1024
	r := []rune(caption)
	if len(r) <= limit {
		return caption
	}
	inTag := false
	cut := 0
	for i := 0; i < limit-8 && i < len(r); i++ {
		switch r[i] {
		case '<':
			inTag = true
		case '>':
			inTag = false
		}
		if !inTag {
			cut = i + 1
		}
	}
	out := string(r[:cut])
	for _, tag := range []string{"b", "i"} {
		open := strings.Count(out, "<"+tag+">")
		closed := strings.Count(out, "</"+tag+">")
		if open > closed {
			out += strings.Repeat("</"+tag+">", open-closed)
		}
	}
	return out + "…"
}
