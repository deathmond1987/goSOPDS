package serve

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"gosopds/internal/auth"
	"gosopds/internal/booktracker"
	"gosopds/internal/bot"
	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/opds"
	"gosopds/internal/scan"
	"gosopds/internal/search"
	"gosopds/internal/store"
	"gosopds/internal/torrent"
	"gosopds/internal/web"
)

var (
	srvShutdownTimeout = 5 * time.Second
	bgShutdownTimeout  = 20 * time.Second
)

type bgGroup struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	wg      sync.WaitGroup
	stopped bool
}

func newBGGroup(parent context.Context) *bgGroup {
	ctx, cancel := context.WithCancel(parent)
	return &bgGroup{ctx: ctx, cancel: cancel}
}

func (g *bgGroup) start(fn func()) {
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return
	}
	g.wg.Add(1)
	g.mu.Unlock()
	go func() {
		defer g.wg.Done()
		fn()
	}()
}

func (g *bgGroup) drain(timeout time.Duration) bool {
	g.mu.Lock()
	g.stopped = true
	g.mu.Unlock()
	g.cancel()
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func stopBackground(g *bgGroup, cronStop func(), closeStore func() error, timeout time.Duration, log *slog.Logger) {
	cronStop()
	if !g.drain(timeout) {
		log.Error("shutdown: background tasks did not finish in time", "timeout", timeout.String())
	}
	if err := closeStore(); err != nil {
		log.Error("shutdown: store close failed", "error", err)
	}
}

type resyncTrigger struct {
	mu     sync.Mutex
	busy   bool
	queued bool
	start  func(fn func())
	resync func() error
	log    *slog.Logger
}

func newResyncTrigger(start func(fn func()), resync func() error, log *slog.Logger) *resyncTrigger {
	return &resyncTrigger{start: start, resync: resync, log: log}
}

func (t *resyncTrigger) request() {
	t.mu.Lock()
	if t.busy {
		t.queued = true
		t.mu.Unlock()
		return
	}
	t.busy = true
	t.mu.Unlock()
	t.start(t.run)
}

func (t *resyncTrigger) run() {
	defer t.settle()
	if err := t.resync(); err != nil {
		t.log.Warn("resync failed", "error", err)
	}
}

func (t *resyncTrigger) settle() {
	t.mu.Lock()
	replay := t.queued
	t.queued = false
	t.busy = false
	t.mu.Unlock()
	if replay {
		t.request()
	}
}

func attachBooktracker(w *booktracker.Watcher, st *store.Store, cfg config.Config, bg *bgGroup, log *slog.Logger, onApply func()) {
	w.SetOnApply(func(string) { onApply() })
	if !cfg.TelebotEnable {
		return
	}
	w.SetNotifier(func(text string) {
		bg.start(func() {
			if bg.ctx.Err() != nil {
				return
			}
			if errs := bot.Notify(st, cfg, text); len(errs) > 0 {
				log.Warn("не удалось отправить уведомление в telegram", "errors", errs)
			}
		})
	})
}

func Run(ctx context.Context, args []string) error {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srvLog := log.With("component", "serve")
	scanLog := log.With("component", "scan")
	watchLog := log.With("component", "watch")
	cronLog := log.With("component", "cron")
	btLog := log.With("component", "booktracker")
	bg := newBGGroup(ctx)
	cronStop := func() {}
	defer func() {
		stopBackground(bg, cronStop, st.Close, bgShutdownTimeout, srvLog)
	}()

	web.ApplyConfigOverrides(&cfg, st)

	if cfg.AdminUser != "" {
		if len(cfg.AdminPass) < 4 {
			return fmt.Errorf("gosopds: GOSOPDS_ADMIN_USER requires GOSOPDS_ADMIN_PASS (min 4 chars)")
		}
		created, err := auth.EnsureUser(st, cfg.AdminUser, cfg.AdminPass, true)
		if err != nil {
			return fmt.Errorf("auth: %w", err)
		}
		if created {
			fmt.Println("gosopds: admin user created:", cfg.AdminUser)
		}
	}

	cv := covers.NewCache(st, cfg)

	trEngine := torrent.NewEngine(st, cfg, log.With("component", "torrent"))

	bg.start(func() { search.BackfillTitles(bg.ctx, st, log.With("component", "backfill")) })
	liveCfg := func() config.Config {
		c := cfg
		web.ApplyLiveOverrides(&c, st)
		return c
	}
	scans := newScanQueue()
	runScan := func(source string) { scans.request(source, scanLog) }
	bg.start(func() {
		scans.run(bg.ctx, func(source string) {
			scanLog.Info("scan started", "source", source)
			s := scan.New(st, liveCfg(), scanLog)
			stats, err := s.Scan(bg.ctx)
			if err != nil {
				scanLog.Error("scan failed", "source", source, "error", err)
				return
			}
			scanLog.Info("scan finished", "source", source,
				"added", stats.BooksAdded.Load(),
				"unchanged", stats.BooksUnchanged.Load(),
				"deleted", stats.BooksDeleted.Load(),
				"bad_files", stats.BadFiles.Load(),
				"files_done", stats.FilesDone.Load(), "files_total", stats.FilesTotal.Load(),
				"elapsed", stats.Elapsed.String())
		}, scanLog)
	})
	if cfg.ScanStartDirectly {
		bg.start(func() { runScan("start_directly") })
	}
	if cfg.ScanWatch {
		watchLog.Info("started", "interval", cfg.ScanWatchInterval.String())
	} else {
		watchLog.Info("off at start, GOSOPDS_SCAN_WATCH is re-read from settings on every tick")
	}
	bg.start(func() {
		for {
			wait := liveCfg().ScanWatchInterval
			if wait <= 0 {
				wait = 60 * time.Second
			}
			timer := time.NewTimer(wait)
			select {
			case <-bg.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				live := liveCfg()
				if !live.ScanWatch || scans.running() {
					continue
				}
				if pending := scan.FindPendingInpx(st, live); len(pending) > 0 {
					watchLog.Info("pending inpx detected", "count", len(pending))
					runScan("watch_inpx")
				}
			}
		}
	})
	spec := scanCronSpec(cfg)
	c := newScheduler(cfg, func() {
		n, err := auth.PurgeSessions(st)
		if err != nil {
			cronLog.Warn("session purge failed", "error", err)
		} else if n > 0 {
			cronLog.Info("purged expired sessions", "count", n)
		}
	}, func() { runScan("cron") }, cronLog)
	c.Start()
	stopped := make(chan struct{})
	cronStop = func() { close(stopped) }
	bg.start(func() {
		<-stopped
		<-c.Stop().Done()
	})
	if cfg.ScanScheduled {
		cronLog.Info("scan scheduler started", "spec", spec)
	} else {
		cronLog.Info("scheduled scan disabled: GOSOPDS_SCAN_SCHEDULED=false, cron keeps session purge only")
	}
	if cfg.TelebotEnable {
		botDone := bot.Start(bg.ctx, st, cv, cfg, log.With("component", "bot"))
		bg.start(func() { <-botDone })
		srvLog.Info("telegram bot started")
	} else {
		srvLog.Info("telegram bot disabled", "reason", "GOSOPDS_TELEBOT_ENABLE=false")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz(st))
	opdsSrv := opds.NewServer(st, cv, cfg)
	opdsSrv.SetConverterLog(log.With("component", "converter"))
	opdsSrv.Register(mux)
	webSrv := web.NewServer(st, cv, cfg)
	webSrv.SetBaseContext(bg.ctx)
	if _, explicit := os.LookupEnv("GOSOPDS_TORRENT_MAGNET"); !explicit {
		if err := torrent.SeedDefaultMagnet(st); err != nil {
			srvLog.Warn("не удалось записать magnet по умолчанию", "error", err)
		}
	}
	trEngine.SetScanCallback(runScan)
	bg.start(func() { trEngine.Run(bg.ctx) })
	webSrv.SetTorrentEngine(trEngine)
	btWatcher := booktracker.NewWatcher(st, btLog)
	btResync := newResyncTrigger(bg.start, func() error { return trEngine.Resync(bg.ctx) }, btLog)
	attachBooktracker(btWatcher, st, cfg, bg, btLog, btResync.request)
	bg.start(func() { btWatcher.Run(bg.ctx) })
	webSrv.SetBooktrackerWatcher(btWatcher)
	webSrv.Register(mux)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           opdsSrv.Handler(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), srvShutdownTimeout)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	fmt.Println("gosopds: listening on", cfg.ListenAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func scanCronSpec(cfg config.Config) string {
	return fmt.Sprintf("%s %s %s * %s", cfg.ScanShedMin, cfg.ScanShedHour, cfg.ScanShedDay, cfg.ScanShedDow)
}

func newScheduler(cfg config.Config, purge func(), runScan func(), log *slog.Logger) *cron.Cron {
	c := cron.New()
	if cfg.ScanScheduled {
		if _, err := c.AddFunc(scanCronSpec(cfg), runScan); err != nil {
			log.Error("scheduled scan disabled: bad spec", "spec", scanCronSpec(cfg), "error", err)
		}
	}
	if _, err := c.AddFunc("@daily", purge); err != nil {
		log.Error("session purge job rejected", "error", err)
	}
	return c
}

func healthz(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := st.Ping(); err != nil {
			http.Error(w, `{"status":"store_down"}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"status":"ok"}`)
	}
}
