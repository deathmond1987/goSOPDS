package rutracker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
	"gosopds/internal/torrent"
)

const (
	defaultBase     = "https://rutracker.org"
	defaultInterval = 300 * time.Second
	minInterval     = 60 * time.Second
	magnetKey       = "GOSOPDS_TORRENT_MAGNET"
	torrentKey      = "GOSOPDS_TORRENT_TORRENT"
	cookieName      = "bb_data"
)

type Settings struct {
	Enabled     bool
	URL         string
	Username    string
	Password    string
	Cookie      string
	Interval    time.Duration
	AutoApply   bool
	TorrentFile bool
	Notify      bool
	Proxy       string
}

func LoadSettings(st *store.Store) Settings {
	s := Settings{Interval: defaultInterval}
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
		get("GOSOPDS_RUTRACKER_URL", &s.URL)
		get("GOSOPDS_RUTRACKER_USERNAME", &s.Username)
		get("GOSOPDS_RUTRACKER_PASSWORD", &s.Password)
		get("GOSOPDS_RUTRACKER_COOKIE", &s.Cookie)
		get("GOSOPDS_PROXY", &s.Proxy)
		getBool(b, "GOSOPDS_RUTRACKER_ENABLE", &s.Enabled, false)
		getBool(b, "GOSOPDS_RUTRACKER_AUTOAPPLY", &s.AutoApply, true)
		getBool(b, "GOSOPDS_RUTRACKER_TORRENT", &s.TorrentFile, true)
		getBool(b, "GOSOPDS_RUTRACKER_NOTIFY", &s.Notify, true)
		get("GOSOPDS_RUTRACKER_INTERVAL", &interval)
		return nil
	})
	s.URL = strings.TrimSpace(s.URL)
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
	cfg      config.Config
	log      *slog.Logger
	onApply  func(magnet string)
	notifyFn func(text string)

	mu          sync.Mutex
	cookie      string
	lastCheck   time.Time
	lastError   string
	warning     string
	detectedID  string
	appliedHash string
	appliedAt   string
	torrentFile string
	checks      int64
	updates     int64
}

func NewWatcher(st *store.Store, cfg config.Config, log *slog.Logger) *Watcher {
	if log == nil {
		log = slog.New(slog.NewTextHandler(&nullWriter{}, nil))
	}
	return &Watcher{st: st, cfg: cfg, log: log}
}

type nullWriter struct{}

func (nullWriter) Write(p []byte) (int, error) { return len(p), nil }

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
				w.log.Error("rutracker: check failed", "error", err)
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
	HasCookie    bool   `json:"has_cookie"`
	HasCreds     bool   `json:"has_credentials"`
	LastCheck    string `json:"last_check,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	Warning      string `json:"warning,omitempty"`
	Checks       int64  `json:"checks"`
	Updates      int64  `json:"updates"`
	DetectedHash string `json:"detected_hash,omitempty"`
	AppliedHash  string `json:"applied_hash,omitempty"`
	AppliedAt    string `json:"applied_at,omitempty"`
	TorrentFile  string `json:"torrent_file,omitempty"`
	CurrentHash  string `json:"current_hash,omitempty"`
	MagnetSet    bool   `json:"magnet_set"`
	LoginURL     string `json:"login_url"`
}

func (w *Watcher) Status() StatusDoc {
	s := LoadSettings(w.st)
	doc := StatusDoc{
		Enabled:   s.Enabled,
		URL:       s.URL,
		Interval:  int(s.Interval.Seconds()),
		AutoApply: s.AutoApply,
		HasCookie: s.Cookie != "" || w.sessionCookie() != "",
		HasCreds:  s.Username != "" && s.Password != "",
		LoginURL:  defaultBase + "/forum/login.php",
	}
	if id, err := parseTopicID(s.URL); err == nil {
		doc.TopicID = id
	}
	w.mu.Lock()
	doc.LastCheck = formatTime(w.lastCheck)
	doc.LastError = w.lastError
	doc.Warning = w.warning
	doc.DetectedHash = w.detectedID
	doc.AppliedHash = w.appliedHash
	doc.AppliedAt = w.appliedAt
	doc.TorrentFile = w.torrentFile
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

func (w *Watcher) sessionCookie() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cookie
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
		err := fmt.Errorf("rutracker: URL темы не задан (GOSOPDS_RUTRACKER_URL)")
		w.recordFail(err)
		return err
	}
	topicID, err := parseTopicID(s.URL)
	if err != nil {
		w.recordFail(err)
		return err
	}
	topicURL, err := topicURLFor(s.URL, topicID)
	if err != nil {
		w.recordFail(err)
		return err
	}

	w.checks++
	body, err := w.fetchTopic(ctx, s, topicURL, topicID)
	if err != nil {
		w.recordFail(err)
		return err
	}

	found := ExtractMagnets(body)
	if len(found) == 0 {
		err := fmt.Errorf("rutracker: в теме не найдено magnet-ссылок")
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
		w.recordOK("")
		return nil
	}

	w.log.Info("rutracker: обновление раздачи обнаружено",
		"topic", topicID, "infohash", pick.Hash)
	w.mu.Lock()
	w.detectedID = pick.Hash
	w.mu.Unlock()

	if !s.AutoApply {
		w.recordOK("")
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — найдено обновление раздачи (infohash %s), автоприменение выключено", topicID, pick.Hash))
		return fmt.Errorf("rutracker: обнаружен новый magnet (%s), автоприменение выключено", pick.Hash)
	}

	torrentPath := ""
	warn := ""
	if s.TorrentFile {
		if links := ExtractTorrentLinks(body, topicURL); len(links) > 0 {
			data, ferr := w.fetchFile(ctx, s, links[0])
			switch {
			case ferr != nil:
				warn = fmt.Sprintf(".torrent скачать не удалось (%v) — применён magnet", ferr)
			case !validBencode(data):
				warn = ".torrent получен в повреждённом виде — применён magnet"
			default:
				torrentPath, ferr = w.saveTorrentFile(topicID, pick.Hash, data)
				if ferr != nil {
					warn = fmt.Sprintf(".torrent не сохранён (%v) — применён magnet", ferr)
					torrentPath = ""
				}
			}
		}
	}

	if err := w.saveSetting(magnetKey, pick.Magnet); err != nil {
		w.recordFail(err)
		return err
	}
	if torrentPath != "" {
		if serr := w.saveSetting(torrentKey, torrentPath); serr != nil {
			warn = fmt.Sprintf(".torrent сохранён (%s), но путь не записан в настройки (%v)", torrentPath, serr)
		}
	}
	w.mu.Lock()
	w.appliedHash = pick.Hash
	w.appliedAt = store.NowRFC3339()
	w.torrentFile = torrentPath
	w.updates++
	onApply := w.onApply
	w.mu.Unlock()
	w.log.Info("rutracker: magnet применён, запуск дельта-синхронизации",
		"infohash", pick.Hash, "torrent_file", torrentPath)
	if torrentPath != "" {
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — обновление раздачи применено: infohash %s, скачан .torrent %s, начата дельта-докачка", topicID, pick.Hash, torrentPath))
	} else if warn != "" {
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — обновление раздачи применено (infohash %s), но %s", topicID, pick.Hash, warn))
	} else {
		w.notify(s, fmt.Sprintf("rutracker: тема t=%s — обновление раздачи применено: infohash %s, начата дельта-докачка", topicID, pick.Hash))
	}
	if onApply != nil {
		onApply(pick.Magnet)
	}
	w.recordOK(warn)
	return nil
}

func validBencode(data []byte) bool {
	return len(data) > 50 && data[0] == 'd'
}

func (w *Watcher) saveTorrentFile(topicID, hash string, data []byte) (string, error) {
	dir := filepath.Join(w.cfg.DataDir, "rutracker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s.torrent", topicID, hash)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.Name() != name && strings.HasSuffix(e.Name(), ".torrent") {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return path, nil
}

func (w *Watcher) recordFail(err error) {
	w.mu.Lock()
	w.lastCheck = time.Now()
	w.lastError = err.Error()
	w.checks--
	w.mu.Unlock()
}

func (w *Watcher) recordOK(warn string) {
	w.mu.Lock()
	w.lastCheck = time.Now()
	w.lastError = ""
	w.warning = warn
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
