package booktracker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
	"gosopds/internal/torrent"
)

const (
	defaultBase     = "https://booktracker.org"
	defaultTopicURL = defaultBase + "/viewtopic.php?t=46979"
	defaultInterval = 7 * 24 * time.Hour
	minInterval     = 60 * time.Second
	magnetKey       = "GOSOPDS_TORRENT_MAGNET"
	userAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	maxBodySize     = 8 << 20
)

type Settings struct {
	Enabled   bool
	URL       string
	Interval  time.Duration
	AutoApply bool
	Notify    bool
	Proxy     string
}

func LoadSettings(st *store.Store) Settings {
	s := Settings{
		Enabled:   true,
		URL:       defaultTopicURL,
		Interval:  defaultInterval,
		AutoApply: true,
		Notify:    true,
	}
	var interval string
	_ = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("settings"))
		get := func(key string, dst *string) {
			if v := b.Get([]byte(key)); v != nil {
				var rec store.Setting
				if json.Unmarshal(v, &rec) == nil {
					*dst = rec.Value
				}
			}
		}
		get("GOSOPDS_BOOKTRACKER_URL", &s.URL)
		get("GOSOPDS_PROXY", &s.Proxy)
		getBool(b, "GOSOPDS_BOOKTRACKER_ENABLE", &s.Enabled, true)
		getBool(b, "GOSOPDS_BOOKTRACKER_AUTOAPPLY", &s.AutoApply, true)
		getBool(b, "GOSOPDS_BOOKTRACKER_NOTIFY", &s.Notify, true)
		get("GOSOPDS_BOOKTRACKER_INTERVAL", &interval)
		return nil
	})
	s.URL = strings.TrimSpace(s.URL)
	if v := strings.TrimSpace(os.Getenv("GOSOPDS_BOOKTRACKER_ENABLE")); v != "" {
		s.Enabled = v == "true" || v == "1" || strings.EqualFold(v, "yes") || strings.EqualFold(v, "on")
	}
	if n, err := parseIntervalSeconds(interval); err == nil {
		s.Interval = time.Duration(n) * time.Second
	}
	if s.Interval < minInterval {
		s.Interval = minInterval
	}
	return s
}

func parseIntervalSeconds(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("empty")
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("non-positive")
	}
	return n, nil
}

func getBool(b *bolt.Bucket, key string, dst *bool, def bool) {
	*dst = def
	if v := b.Get([]byte(key)); v != nil {
		var rec store.Setting
		if json.Unmarshal(v, &rec) == nil {
			*dst = rec.Value == "true"
		}
	}
}

type Watcher struct {
	st       *store.Store
	log      *slog.Logger
	onApply  func(magnet string)
	notifyFn func(text string)

	mu          sync.Mutex
	client      *http.Client
	clientProxy string
	lastCheck   time.Time
	lastError   string
	detectedID  string
	appliedHash string
	appliedAt   string
	checks      int64
	updates     int64
}

func NewWatcher(st *store.Store, log *slog.Logger) *Watcher {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Watcher{st: st, log: log}
}

func (w *Watcher) SetOnApply(fn func(magnet string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onApply = fn
}

// SetNotifier задаёт функцию отправки уведомлений (например, в Telegram).
func (w *Watcher) SetNotifier(fn func(text string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.notifyFn = fn
}

func (w *Watcher) notify(s Settings, text string) {
	w.mu.Lock()
	fn := w.notifyFn
	w.mu.Unlock()
	if fn == nil || !s.Notify {
		return
	}
	fn(text)
}

func (w *Watcher) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s := LoadSettings(w.st)
			if !s.Enabled || s.URL == "" {
				continue
			}
			w.mu.Lock()
			last := w.lastCheck
			w.mu.Unlock()
			if time.Since(last) < s.Interval {
				continue
			}
			if err := w.Check(ctx); err != nil {
				w.log.Error("booktracker: check failed", "error", err)
			}
		}
	}
}

type StatusDoc struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url"`
	TopicID      string `json:"topic_id,omitempty"`
	Interval     int    `json:"interval_seconds"`
	AutoApply    bool   `json:"auto_apply"`
	LastCheck    string `json:"last_check,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	Checks       int64  `json:"checks"`
	Updates      int64  `json:"updates"`
	DetectedHash string `json:"detected_hash,omitempty"`
	AppliedHash  string `json:"applied_hash,omitempty"`
	AppliedAt    string `json:"applied_at,omitempty"`
	CurrentHash  string `json:"current_hash,omitempty"`
	MagnetSet    bool   `json:"magnet_set"`
	DefaultURL   string `json:"default_url"`
}

func (w *Watcher) Status() StatusDoc {
	s := LoadSettings(w.st)
	doc := StatusDoc{
		Enabled:    s.Enabled,
		URL:        s.URL,
		Interval:   int(s.Interval.Seconds()),
		AutoApply:  s.AutoApply,
		DefaultURL: defaultTopicURL,
	}
	if id, err := parseTopicID(s.URL); err == nil {
		doc.TopicID = id
	}
	w.mu.Lock()
	doc.LastCheck = formatTime(w.lastCheck)
	doc.LastError = w.lastError
	doc.DetectedHash = w.detectedID
	doc.AppliedHash = w.appliedHash
	doc.AppliedAt = w.appliedAt
	doc.Checks = w.checks
	doc.Updates = w.updates
	w.mu.Unlock()
	if cur, ok := w.currentMagnet(); ok {
		doc.MagnetSet = true
		if m, err := torrent.ParseMagnet(cur); err == nil {
			doc.CurrentHash = m.InfoHash
		}
	}
	return doc
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (w *Watcher) currentMagnet() (string, bool) {
	var val string
	_ = w.st.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket([]byte("settings")).Get([]byte(magnetKey)); v != nil {
			var rec store.Setting
			if json.Unmarshal(v, &rec) == nil {
				val = rec.Value
			}
		}
		return nil
	})
	return strings.TrimSpace(val), val != ""
}

func (w *Watcher) Check(ctx context.Context) error {
	s := LoadSettings(w.st)
	if s.URL == "" {
		err := fmt.Errorf("booktracker: URL темы не задан (GOSOPDS_BOOKTRACKER_URL)")
		w.recordFail(err)
		return err
	}
	topicID, err := parseTopicID(s.URL)
	if err != nil {
		w.recordFail(err)
		return err
	}
	topicURL := topicURLFor(s.URL, topicID)

	w.checks++
	body, err := w.fetchTopic(ctx, topicURL, s.Proxy)
	if err != nil {
		w.recordFail(err)
		return err
	}

	found := ExtractMagnets(body)
	if len(found) == 0 {
		err := fmt.Errorf("booktracker: в теме не найдено magnet-ссылок")
		w.recordFail(err)
		return err
	}

	current := ""
	if cur, ok := w.currentMagnet(); ok {
		if m, perr := torrent.ParseMagnet(cur); perr == nil {
			current = m.InfoHash
		}
	}
	pick := PickLatest(found, current)
	if pick == nil {
		w.recordOK()
		return nil
	}

	w.log.Info("booktracker: обновление раздачи обнаружено",
		"topic", topicID, "infohash", pick.Hash)
	w.mu.Lock()
	w.detectedID = pick.Hash
	w.mu.Unlock()

	if !s.AutoApply {
		w.recordOK()
		w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обнаружено обновление раздачи (infohash %s), автоприменение выключено", topicID, pick.Hash))
		return fmt.Errorf("booktracker: обнаружен новый magnet (%s), автоприменение выключено", pick.Hash)
	}

	if err := w.saveSetting(magnetKey, pick.Magnet); err != nil {
		w.recordFail(err)
		return err
	}
	w.mu.Lock()
	w.appliedHash = pick.Hash
	w.appliedAt = store.NowRFC3339()
	w.updates++
	onApply := w.onApply
	w.mu.Unlock()
	w.log.Info("booktracker: magnet применён, запуск дельта-синхронизации",
		"infohash", pick.Hash)
	w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обновление раздачи применено: infohash %s, начата дельта-докачка", topicID, pick.Hash))
	if onApply != nil {
		onApply(pick.Magnet)
	}
	w.recordOK()
	return nil
}

func (w *Watcher) fetchTopic(ctx context.Context, topicURL, proxyRaw string) (string, error) {
	client := w.httpClient(proxyRaw)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, topicURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "ru,en;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("booktracker: запрос темы: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("booktracker: тема %s вернула HTTP %d", topicURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize))
	if err != nil {
		return "", fmt.Errorf("booktracker: чтение тела ответа: %v", err)
	}
	return string(body), nil
}

func (w *Watcher) httpClient(proxyRaw string) *http.Client {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.client != nil && w.clientProxy == strings.TrimSpace(proxyRaw) {
		return w.client
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 5 * time.Second,
	}
	if raw := strings.TrimSpace(proxyRaw); raw != "" {
		u, err := parseProxyURL(raw)
		if err != nil {
			w.log.Warn("booktracker: некорректный прокси, подключаемся напрямую", "error", err)
		} else {
			applyProxy(tr, u)
		}
	}
	w.client = &http.Client{Transport: tr, Timeout: 60 * time.Second}
	w.clientProxy = strings.TrimSpace(proxyRaw)
	return w.client
}

func (w *Watcher) recordFail(err error) {
	w.mu.Lock()
	w.lastCheck = time.Now()
	w.lastError = err.Error()
	w.checks--
	w.mu.Unlock()
}

func (w *Watcher) recordOK() {
	w.mu.Lock()
	w.lastCheck = time.Now()
	w.lastError = ""
	w.mu.Unlock()
}

func (w *Watcher) saveSetting(key, value string) error {
	rec := store.Setting{Value: value, UpdateTime: store.NowRFC3339()}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return w.st.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
}
