package booktracker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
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

	ApplyModeOff     = "false"
	ApplyModeConfirm = "confirm"
	ApplyModeAuto    = "true"
)

// previewTimeout — лимит на получение метаданных раздачи (ut_metadata) перед
// применением/sanity-гейтом. var — для подмены в тестах.
var previewTimeout = 2 * time.Minute

type Settings struct {
	Enabled   bool
	URL       string
	Interval  time.Duration
	ApplyMode string
	MaxSizeGB int
	MaxFiles  int
	Notify    bool
	Proxy     string
}

func normalizeApplyMode(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return ApplyModeAuto, true
	case "false", "0", "no", "off":
		return ApplyModeOff, true
	case ApplyModeConfirm:
		return ApplyModeConfirm, true
	}
	return "", false
}

func LoadSettings(st *store.Store) Settings {
	s := Settings{
		Enabled:   true,
		URL:       defaultTopicURL,
		Interval:  defaultInterval,
		ApplyMode: ApplyModeConfirm,
		MaxSizeGB: 2048,
		MaxFiles:  20000,
		Notify:    true,
	}
	var interval string
	var applyMode string
	var maxSizeGB string
	var maxFiles string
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
		get("GOSOPDS_BOOKTRACKER_AUTOAPPLY", &applyMode)
		get("GOSOPDS_BOOKTRACKER_MAX_SIZE_GB", &maxSizeGB)
		get("GOSOPDS_BOOKTRACKER_MAX_FILES", &maxFiles)
		getBool(b, "GOSOPDS_BOOKTRACKER_NOTIFY", &s.Notify, true)
		get("GOSOPDS_BOOKTRACKER_INTERVAL", &interval)
		return nil
	})
	if mode, ok := normalizeApplyMode(applyMode); ok {
		s.ApplyMode = mode
	}
	if v := os.Getenv("GOSOPDS_BOOKTRACKER_AUTOAPPLY"); v != "" {
		if mode, ok := normalizeApplyMode(v); ok {
			s.ApplyMode = mode
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(maxSizeGB)); err == nil && n >= 1 {
		s.MaxSizeGB = n
	}
	if n, err := strconv.Atoi(strings.TrimSpace(maxFiles)); err == nil && n >= 1 {
		s.MaxFiles = n
	}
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
	n, err := strconv.Atoi(raw)
	if err != nil {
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
			*dst = softBool(key, rec.Value, def)
		}
	}
}

// softBool — мягкий диалект булевых значений проекта (true/1/yes/on, false/0/no/off,
// мусор → def + Warn), общий с config.envBool и web.parseBoolSetting.
func softBool(key, v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	slog.Warn("booktracker: некорректное булево значение, использую значение по умолчанию",
		"key", key, "value", v, "default", def)
	return def
}

type PendingUpdate struct {
	Magnet     string
	Hash       string
	Name       string
	Size       int64
	FileCount  int
	DetectedAt string
	PreviewOK  bool
	GateErr    string
}

type Watcher struct {
	st        *store.Store
	log       *slog.Logger
	onApply   func(magnet string)
	notifyFn  func(text string)
	previewFn func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error)

	mu          sync.Mutex
	client      *http.Client
	clientProxy string
	lastCheck   time.Time
	lastError   string
	detectedID  string
	appliedHash string
	appliedAt   string
	pending     *PendingUpdate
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
	w.notifyFn = fn
	w.mu.Unlock()
}

// SetPreviewFn подменяет получение метаданных раздачи (используется в тестах).
func (w *Watcher) SetPreviewFn(fn func(ctx context.Context, magnet, proxy string, log *slog.Logger) (*torrent.PreviewInfo, error)) {
	w.mu.Lock()
	w.previewFn = fn
	w.mu.Unlock()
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

type PendingDoc struct {
	Hash       string `json:"hash"`
	Name       string `json:"name,omitempty"`
	Size       int64  `json:"size,omitempty"`
	FileCount  int    `json:"file_count,omitempty"`
	DetectedAt string `json:"detected_at"`
	PreviewOK  bool   `json:"preview_ok"`
	GateErr    string `json:"gate_error,omitempty"`
}

type StatusDoc struct {
	Enabled      bool        `json:"enabled"`
	URL          string      `json:"url"`
	TopicID      string      `json:"topic_id,omitempty"`
	Interval     int         `json:"interval_seconds"`
	ApplyMode    string      `json:"apply_mode"`
	MaxSizeGB    int         `json:"max_size_gb"`
	MaxFiles     int         `json:"max_files"`
	Pending      *PendingDoc `json:"pending,omitempty"`
	LastCheck    string      `json:"last_check,omitempty"`
	LastError    string      `json:"last_error,omitempty"`
	Checks       int64       `json:"checks"`
	Updates      int64       `json:"updates"`
	DetectedHash string      `json:"detected_hash,omitempty"`
	AppliedHash  string      `json:"applied_hash,omitempty"`
	AppliedAt    string      `json:"applied_at,omitempty"`
	CurrentHash  string      `json:"current_hash,omitempty"`
	MagnetSet    bool        `json:"magnet_set"`
	DefaultURL   string      `json:"default_url"`
}

func (w *Watcher) Status() StatusDoc {
	s := LoadSettings(w.st)
	doc := StatusDoc{
		Enabled:    s.Enabled,
		URL:        s.URL,
		Interval:   int(s.Interval.Seconds()),
		ApplyMode:  s.ApplyMode,
		MaxSizeGB:  s.MaxSizeGB,
		MaxFiles:   s.MaxFiles,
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
	if p := w.pending; p != nil {
		doc.Pending = &PendingDoc{
			Hash:       p.Hash,
			Name:       p.Name,
			Size:       p.Size,
			FileCount:  p.FileCount,
			DetectedAt: p.DetectedAt,
			PreviewOK:  p.PreviewOK,
			GateErr:    p.GateErr,
		}
	}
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
	topicURL, err := topicURLFor(s.URL, topicID)
	if err != nil {
		w.recordFail(err)
		return err
	}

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

	if s.ApplyMode != ApplyModeAuto {
		w.mu.Lock()
		dup := w.pending != nil && w.pending.Hash == pick.Hash
		w.mu.Unlock()
		if dup {
			w.recordOK()
			return nil
		}
	}

	preview, perr := w.preview(ctx, pick.Magnet, s.Proxy)
	gateErr := ""
	if perr != nil {
		gateErr = "метаданные раздачи недоступны: " + perr.Error()
	} else if verr := validatePreview(preview, s.MaxSizeGB, s.MaxFiles); verr != nil {
		gateErr = verr.Error()
	}

	switch s.ApplyMode {
	case ApplyModeOff:
		w.recordOK()
		w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обнаружено обновление раздачи (infohash %s), автоприменение выключено", topicID, pick.Hash))
		return fmt.Errorf("booktracker: обнаружен новый magnet (%s), автоприменение выключено", pick.Hash)
	case ApplyModeConfirm:
		w.setPending(pick, preview, perr, gateErr)
		w.recordOK()
		w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обнаружено обновление раздачи, требуется подтверждение\n%s\nПрименить: Админка → Торрент → «Применить обновление»", topicID, updateDataText(pick, preview, perr, gateErr)))
		return nil
	default:
		if gateErr != "" {
			w.setPending(pick, preview, perr, gateErr)
			w.recordOK()
			w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обновление раздачи НЕ применено автоматически: %s\n%s\nПри необходимости подтвердите в Админке → Торрент", topicID, gateErr, updateDataText(pick, preview, perr, gateErr)))
			return fmt.Errorf("booktracker: обновление не применено: %s", gateErr)
		}
		if err := w.applyMagnet(pick.Magnet, pick.Hash); err != nil {
			w.recordFail(err)
			return err
		}
		w.log.Info("booktracker: magnet применён, запуск дельта-синхронизации",
			"infohash", pick.Hash)
		w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обновление раздачи применено, начата дельта-докачка\n%s", topicID, updateDataText(pick, preview, perr, "")))
		w.recordOK()
		return nil
	}
}

func (w *Watcher) preview(ctx context.Context, magnet, proxy string) (*torrent.PreviewInfo, error) {
	w.mu.Lock()
	fn := w.previewFn
	w.mu.Unlock()
	if fn == nil {
		fn = torrent.PreviewMeta
	}
	pctx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	return fn(pctx, magnet, proxy, w.log)
}

func (w *Watcher) setPending(pick *MagnetRef, preview *torrent.PreviewInfo, perr error, gateErr string) {
	p := &PendingUpdate{
		Magnet:     pick.Magnet,
		Hash:       pick.Hash,
		DetectedAt: store.NowRFC3339(),
		PreviewOK:  preview != nil && perr == nil,
		GateErr:    gateErr,
	}
	if preview != nil {
		p.Name = preview.Name
		p.Size = preview.Size
		p.FileCount = preview.FileCount
	}
	w.mu.Lock()
	w.pending = p
	w.mu.Unlock()
}

func (w *Watcher) applyMagnet(magnet, hash string) error {
	if err := w.saveSetting(magnetKey, magnet); err != nil {
		return err
	}
	w.mu.Lock()
	w.appliedHash = hash
	w.appliedAt = store.NowRFC3339()
	w.updates++
	w.pending = nil
	onApply := w.onApply
	w.mu.Unlock()
	if onApply != nil {
		onApply(magnet)
	}
	return nil
}

// ApplyPending применяет обновление, ожидающее подтверждения (кнопка в
// админке): повторяет preview, прогоняет sanity-гейт и только затем сохраняет
// magnet и запускает дельта-докачку.
func (w *Watcher) ApplyPending(ctx context.Context) error {
	w.mu.Lock()
	p := w.pending
	w.mu.Unlock()
	if p == nil {
		return fmt.Errorf("booktracker: нет обновления, ожидающего подтверждения")
	}
	s := LoadSettings(w.st)
	preview, perr := w.preview(ctx, p.Magnet, s.Proxy)
	if perr != nil {
		return fmt.Errorf("booktracker: метаданные недоступны, применение отклонено: %w", perr)
	}
	if err := validatePreview(preview, s.MaxSizeGB, s.MaxFiles); err != nil {
		return fmt.Errorf("booktracker: sanity-гейт отклонил раздачу: %w", err)
	}
	if err := w.applyMagnet(p.Magnet, p.Hash); err != nil {
		return err
	}
	topicID, _ := parseTopicID(s.URL)
	w.log.Info("booktracker: magnet применён вручную (подтверждение), запуск дельта-синхронизации",
		"infohash", p.Hash)
	w.notify(s, fmt.Sprintf("booktracker: тема t=%s — обновление раздачи применено вручную: infohash %s, начата дельта-докачка", topicID, p.Hash))
	return nil
}

func updateDataText(pick *MagnetRef, preview *torrent.PreviewInfo, perr error, gateErr string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Infohash: %s", pick.Hash)
	if preview != nil && perr == nil {
		name := strings.TrimSpace(preview.Name)
		if rs := []rune(name); len(rs) > 120 {
			name = string(rs[:120]) + "…"
		}
		if name != "" {
			fmt.Fprintf(&b, "\nИмя: %s", name)
		}
		fmt.Fprintf(&b, "\nРазмер: %s, файлов: %d", humanSize(preview.Size), preview.FileCount)
	} else {
		fmt.Fprintf(&b, "\nМетаданные недоступны: %v", perr)
	}
	if gateErr != "" && preview != nil {
		fmt.Fprintf(&b, "\nSanity-гейт: %s", gateErr)
	}
	return b.String()
}

func validatePreview(p *torrent.PreviewInfo, maxSizeGB, maxFiles int) error {
	if p == nil {
		return fmt.Errorf("метаданные пусты")
	}
	if p.Size > int64(maxSizeGB)<<30 {
		return fmt.Errorf("размер %s превышает лимит %d ГБ", humanSize(p.Size), maxSizeGB)
	}
	if p.FileCount > maxFiles {
		return fmt.Errorf("файлов %d — больше лимита %d", p.FileCount, maxFiles)
	}
	for _, f := range p.Files {
		if strings.HasPrefix(f, "/") {
			return fmt.Errorf("абсолютный путь в раздаче: %q", f)
		}
		for _, seg := range strings.Split(f, "/") {
			if seg == ".." {
				return fmt.Errorf("недопустимый путь в раздаче: %q", f)
			}
		}
	}
	return nil
}

func humanSize(n int64) string {
	units := []string{"Б", "КБ", "МБ", "ГБ", "ТБ", "ПБ"}
	v := float64(n)
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d Б", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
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
