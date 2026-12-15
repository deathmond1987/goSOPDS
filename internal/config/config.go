package config

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gosopds/internal/logging"
)

const IncompleteDirName = "incomplete"

var cfgLog = logging.Component("config")

const (
	// scanWorkerReserve — ядра, которые остаются писателю bbolt, HTTP и сервисным
	// горутинам: скан упирается в однопоточного писателя, гнать в него все ядра смысла нет.
	scanWorkerReserve = 2
	// scanWorkerMax — потолок воркеров скана.
	scanWorkerMax = 5
)

type Config struct {
	DataDir                   string
	ListenAddr                string
	RootLib                   string
	TempDir                   string
	BookExtensions            string
	InpxEnable                bool
	InpxSkip                  bool
	InpxTestZip               bool
	InpxTestFiles             bool
	ZipScan                   bool
	CoverCacheMB              int
	CoverExtractConc          int
	CoverThumbSize            int
	CoverQuality              int
	ScanWorkers               int
	ScanScheduled             bool
	ScanShedMin               string
	ScanShedHour              string
	ScanShedDay               string
	ScanShedDow               string
	ScanStartDirectly         bool
	ScanWatch                 bool
	ScanWatchInterval         time.Duration
	ScanLogEvery              time.Duration
	AdminUser                 string
	AdminPass                 string
	TelebotEnable             bool
	TelebotToken              string
	TelebotAPIBase            string
	Proxy                     string
	TelebotAllowedUsers       string
	TelebotMaxSearchResults   int
	TelebotBooksPerPage       int
	TelebotMaxFileSize        int64
	TelebotMaxAnnotationChars int
	TorrentMagnet             string
	TorrentTorrentPath        string
	TorrentDir                string
}

func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "sopds.bolt")
}

func (c Config) CacheDir() string {
	return filepath.Join(c.DataDir, "cache", "covers")
}

func Load() Config {
	workers := envInt("GOSOPDS_SCAN_WORKERS", 0)
	if workers <= 0 {
		workers = autoScanWorkers()
	}
	conc := envInt("GOSOPDS_COVER_EXTRACT_CONCURRENCY", 3)
	if conc <= 0 {
		conc = 3
	}
	cacheMB := envInt("GOSOPDS_COVER_CACHE_MB", 512)
	if cacheMB <= 0 {
		cacheMB = 512
	}
	thumb := envInt("GOSOPDS_COVER_THUMB_SIZE", 300)
	if thumb < 50 || thumb > 4000 {
		thumb = 300
	}
	quality := envInt("GOSOPDS_COVER_QUALITY", 75)
	if quality < 1 || quality > 100 {
		quality = 75
	}
	scanLogEvery, err := time.ParseDuration(envOr("GOSOPDS_SCAN_LOG_EVERY", "5s"))
	if err != nil || scanLogEvery <= 0 {
		if err != nil {
			cfgLog.Warn("invalid duration env value, using default", "key", "GOSOPDS_SCAN_LOG_EVERY", "value", os.Getenv("GOSOPDS_SCAN_LOG_EVERY"))
		}
		scanLogEvery = 5 * time.Second
	}
	watchEvery, err := time.ParseDuration(envOr("GOSOPDS_SCAN_WATCH_INTERVAL", "60s"))
	if err != nil || watchEvery < 5*time.Second {
		if err != nil {
			cfgLog.Warn("invalid duration env value, using default", "key", "GOSOPDS_SCAN_WATCH_INTERVAL", "value", os.Getenv("GOSOPDS_SCAN_WATCH_INTERVAL"))
		}
		watchEvery = 60 * time.Second
	}
	maxResults := envInt("GOSOPDS_TELEBOT_MAXSEARCHRESULTS", 10)
	if maxResults <= 0 {
		maxResults = 10
	}
	booksPerPage := envInt("GOSOPDS_TELEBOT_BOOKSPERPAGE", 10)
	if booksPerPage <= 0 {
		booksPerPage = 10
	}
	maxFileSize := envInt64("GOSOPDS_TELEBOT_MAXFILESIZE", 52428800)
	if maxFileSize <= 0 {
		maxFileSize = 52428800
	}
	maxAnnot := envInt("GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH", 300)
	if maxAnnot <= 0 {
		maxAnnot = 300
	}
	return Config{
		DataDir:                   envOr("GOSOPDS_DATA_DIR", "./data"),
		ListenAddr:                envOr("GOSOPDS_LISTEN_ADDR", ":8080"),
		RootLib:                   envOr("GOSOPDS_ROOT_LIB", "/library"),
		TempDir:                   envOr("GOSOPDS_TEMP_DIR", os.TempDir()),
		BookExtensions:            envOr("GOSOPDS_BOOK_EXTENSIONS", ".pdf .djvu .fb2 .epub"),
		InpxEnable:                envBool("GOSOPDS_INPX_ENABLE", true),
		InpxSkip:                  envBool("GOSOPDS_INPX_SKIP_UNCHANGED", true),
		InpxTestZip:               envBool("GOSOPDS_INPX_TEST_ZIP", false),
		InpxTestFiles:             envBool("GOSOPDS_INPX_TEST_FILES", false),
		ZipScan:                   envBool("GOSOPDS_ZIPSCAN", false),
		CoverCacheMB:              cacheMB,
		CoverExtractConc:          conc,
		CoverThumbSize:            thumb,
		CoverQuality:              quality,
		ScanWorkers:               workers,
		ScanScheduled:             envBool("GOSOPDS_SCAN_SCHEDULED", false),
		ScanShedMin:               envOr("GOSOPDS_SCAN_SHED_MIN", "0"),
		ScanShedHour:              envOr("GOSOPDS_SCAN_SHED_HOUR", "03"),
		ScanShedDay:               envOr("GOSOPDS_SCAN_SHED_DAY", "10"),
		ScanShedDow:               envOr("GOSOPDS_SCAN_SHED_DOW", "*"),
		ScanStartDirectly:         envBool("GOSOPDS_SCAN_START_DIRECTLY", true),
		ScanWatch:                 envBool("GOSOPDS_SCAN_WATCH", true),
		ScanWatchInterval:         watchEvery,
		ScanLogEvery:              scanLogEvery,
		AdminUser:                 envOr("GOSOPDS_ADMIN_USER", ""),
		AdminPass:                 envOr("GOSOPDS_ADMIN_PASS", ""),
		TelebotEnable:             envBool("GOSOPDS_TELEBOT_ENABLE", true),
		TelebotToken:              envOr("GOSOPDS_TELEBOT_API_TOKEN", ""),
		TelebotAPIBase:            envOr("GOSOPDS_TELEBOT_API_BASE", "https://api.telegram.org"),
		Proxy:                     envOr("GOSOPDS_PROXY", ""),
		TelebotAllowedUsers:       envOr("GOSOPDS_TELEBOT_ALLOWED_USERS", ""),
		TelebotMaxSearchResults:   maxResults,
		TelebotBooksPerPage:       booksPerPage,
		TelebotMaxFileSize:        maxFileSize,
		TelebotMaxAnnotationChars: maxAnnot,
		TorrentMagnet:             envOr("GOSOPDS_TORRENT_MAGNET", ""),
		TorrentTorrentPath:        envOr("GOSOPDS_TORRENT_TORRENT", ""),
		TorrentDir:                envOr("GOSOPDS_TORRENT_DIR", ""),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	cfgLog.Warn("invalid boolean env value, using default", "key", key, "value", v, "default", def)
	return def
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		cfgLog.Warn("invalid integer env value, using default", "key", key, "value", v, "default", def)
		return def
	}
	return n
}

func envInt64(key string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		cfgLog.Warn("invalid integer env value, using default", "key", key, "value", v, "default", def)
		return def
	}
	return n
}

// autoScanWorkers — число воркеров скана по умолчанию: ядра, доступные процессу,
// с учётом квоты контейнера, минус резерв, потолок scanWorkerMax, пол 1.
// 1–3 ядра дают 1 воркер, 4 — 2, 7 и выше — 5.
func autoScanWorkers() int {
	n := runtime.NumCPU()
	if limit, ok := cgroupCPULimit(); ok && limit < n {
		n = limit
	}
	n -= scanWorkerReserve
	if n > scanWorkerMax {
		n = scanWorkerMax
	}
	if n < 1 {
		n = 1
	}
	return n
}

// cgroupCPULimit — квота CPU контейнера в целых ядрах и признак «лимит задан».
// 0/false — лимита нет (cgroup v2 «max», cgroup v1 «-1») или файлы недоступны.
func cgroupCPULimit() (int, bool) {
	if data, err := os.ReadFile("/sys/fs/cgroup/cpu.max"); err == nil {
		return parseCPUMaxV2(string(data))
	}
	quota, qerr := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_quota_us")
	period, perr := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_period_us")
	if qerr != nil || perr != nil {
		return 0, false
	}
	return parseCPUCFSV1(strings.TrimSpace(string(quota)), strings.TrimSpace(string(period)))
}

// parseCPUMaxV2 — формат cgroup v2 «cpu.max»: "<quota|max> <period>".
func parseCPUMaxV2(data string) (int, bool) {
	fields := strings.Fields(data)
	if len(fields) != 2 || fields[0] == "max" {
		return 0, false
	}
	quota, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || quota <= 0 {
		return 0, false
	}
	period, err := strconv.ParseFloat(fields[1], 64)
	if err != nil || period <= 0 {
		return 0, false
	}
	return ceilCPUs(quota / period), true
}

// parseCPUCFSV1 — формат cgroup v1: cpu.cfs_quota_us (−1 — без лимита) и cpu.cfs_period_us.
func parseCPUCFSV1(quota, period string) (int, bool) {
	q, err := strconv.Atoi(quota)
	if err != nil || q <= 0 {
		return 0, false
	}
	p, err := strconv.Atoi(period)
	if err != nil || p <= 0 {
		return 0, false
	}
	return ceilCPUs(float64(q) / float64(p)), true
}

func ceilCPUs(v float64) int {
	n := int(math.Ceil(v))
	if n < 1 {
		n = 1
	}
	return n
}
