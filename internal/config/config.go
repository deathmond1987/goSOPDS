package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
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
	TorrentPrune              bool
	TorrentDir                string
}

func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "sopds.bolt")
}

func (c Config) CacheDir() string {
	return filepath.Join(c.DataDir, "cache", "covers")
}

func Load() Config {
	workers, _ := strconv.Atoi(envOr("GOSOPDS_SCAN_WORKERS", "0"))
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	conc, _ := strconv.Atoi(envOr("GOSOPDS_COVER_EXTRACT_CONCURRENCY", "3"))
	if conc <= 0 {
		conc = 3
	}
	cacheMB, _ := strconv.Atoi(envOr("GOSOPDS_COVER_CACHE_MB", "512"))
	if cacheMB <= 0 {
		cacheMB = 512
	}
	thumb, _ := strconv.Atoi(envOr("GOSOPDS_COVER_THUMB_SIZE", "300"))
	if thumb < 50 || thumb > 4000 {
		thumb = 300
	}
	quality, _ := strconv.Atoi(envOr("GOSOPDS_COVER_QUALITY", "75"))
	if quality < 1 || quality > 100 {
		quality = 75
	}
	scanLogEvery, err := time.ParseDuration(envOr("GOSOPDS_SCAN_LOG_EVERY", "5s"))
	if err != nil || scanLogEvery <= 0 {
		scanLogEvery = 5 * time.Second
	}
	watchEvery, err := time.ParseDuration(envOr("GOSOPDS_SCAN_WATCH_INTERVAL", "60s"))
	if err != nil || watchEvery < 5*time.Second {
		watchEvery = 60 * time.Second
	}
	maxResults, _ := strconv.Atoi(envOr("GOSOPDS_TELEBOT_MAXSEARCHRESULTS", "10"))
	if maxResults <= 0 {
		maxResults = 10
	}
	booksPerPage, _ := strconv.Atoi(envOr("GOSOPDS_TELEBOT_BOOKSPERPAGE", "10"))
	if booksPerPage <= 0 {
		booksPerPage = 10
	}
	maxFileSize, _ := strconv.ParseInt(envOr("GOSOPDS_TELEBOT_MAXFILESIZE", "52428800"), 10, 64)
	if maxFileSize <= 0 {
		maxFileSize = 52428800
	}
	maxAnnot, _ := strconv.Atoi(envOr("GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH", "300"))
	if maxAnnot <= 0 {
		maxAnnot = 300
	}
	return Config{
		DataDir:                   envOr("GOSOPDS_DATA_DIR", "./data"),
		ListenAddr:                envOr("GOSOPDS_LISTEN_ADDR", ":8080"),
		RootLib:                   envOr("GOSOPDS_ROOT_LIB", "/library"),
		TempDir:                   envOr("GOSOPDS_TEMP_DIR", os.TempDir()),
		BookExtensions:            envOr("GOSOPDS_BOOK_EXTENSIONS", ".pdf .djvu .fb2 .epub .mobi"),
		InpxEnable:                envBool("GOSOPDS_INPX_ENABLE", true),
		InpxSkip:                  envBool("GOSOPDS_INPX_SKIP_UNCHANGED", true),
		InpxTestZip:               envBool("GOSOPDS_INPX_TEST_ZIP", false),
		InpxTestFiles:             envBool("GOSOPDS_INPX_TEST_FILES", false),
		ZipScan:                   envBool("GOSOPDS_ZIPSCAN", true),
		CoverCacheMB:              cacheMB,
		CoverExtractConc:          conc,
		CoverThumbSize:            thumb,
		CoverQuality:              quality,
		ScanWorkers:               workers,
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
		TorrentPrune:              envBool("GOSOPDS_TORRENT_PRUNE", true),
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
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}
