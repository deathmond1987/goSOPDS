package serve

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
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

func Run(ctx context.Context, args []string) error {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer st.Close()

	web.ApplyConfigOverrides(&cfg, st)
	web.SeedConverterSettings(st)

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

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	go search.BackfillTitles(ctx, st, log)
	var scanRunning atomic.Bool
	runScan := func(source string) {
		if !scanRunning.CompareAndSwap(false, true) {
			log.Warn("scan skipped: already running", "source", source)
			return
		}
		defer scanRunning.Store(false)
		log.Info("scan started", "source", source)
		s := scan.New(st, cfg, log)
		stats, err := s.Scan(ctx)
		if err != nil {
			log.Error("scan failed", "source", source, "error", err)
			return
		}
		log.Info("scan finished", "source", source,
			"added", stats.BooksAdded.Load(),
			"unchanged", stats.BooksUnchanged.Load(),
			"deleted", stats.BooksDeleted.Load(),
			"bad_files", stats.BadFiles.Load(),
			"files_done", stats.FilesDone.Load(), "files_total", stats.FilesTotal.Load(),
			"elapsed", stats.Elapsed.String())
	}
	if cfg.ScanStartDirectly {
		go runScan("start_directly")
	}
	if cfg.ScanWatch {
		interval := cfg.ScanWatchInterval
		if interval <= 0 {
			interval = 60 * time.Second
		}
		go func() {
			tick := time.NewTicker(interval)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if scanRunning.Load() {
						continue
					}
					if pending := scan.FindPendingInpx(st, cfg); len(pending) > 0 {
						log.Info("watch: pending inpx detected", "count", len(pending))
						runScan("watch_inpx")
					}
				}
			}
		}()
	}
	spec := scanCronSpec(cfg)
	c := cron.New()
	if _, err := c.AddFunc(spec, func() { runScan("cron") }); err != nil {
		log.Error("scheduler disabled: bad spec", "spec", spec, "error", err)
	} else {
		if _, err := c.AddFunc("@daily", func() {
			n, err := auth.PurgeSessions(st)
			if err != nil {
				log.Warn("session purge failed", "error", err)
			} else if n > 0 {
				log.Info("purged expired sessions", "count", n)
			}
		}); err != nil {
			log.Error("session purge job rejected", "error", err)
		}
		c.Start()
		defer c.Stop()
		log.Info("scan scheduler started", "spec", spec)
	}
	if cfg.TelebotEnable {
		bot.Start(ctx, st, cv, cfg)
		log.Info("telegram bot started")
	} else {
		log.Info("telegram bot disabled", "reason", "GOSOPDS_TELEBOT_ENABLE=false")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz(st))
	opdsSrv := opds.NewServer(st, cv, cfg)
	opdsSrv.Register(mux)
	webSrv := web.NewServer(st, cv, cfg)
	webSrv.SetBaseContext(ctx)
	if _, explicit := os.LookupEnv("GOSOPDS_TORRENT_MAGNET"); !explicit {
		if err := torrent.SeedDefaultMagnet(st); err != nil {
			log.Warn("gosopds: не удалось записать magnet по умолчанию", "error", err)
		}
	}
	trEngine := torrent.NewEngine(st, cfg, log)
	trEngine.SetScanCallback(runScan)
	go trEngine.Run(ctx)
	webSrv.SetTorrentEngine(trEngine)
	btWatcher := booktracker.NewWatcher(st, log)
	btWatcher.SetOnApply(func(string) { go func() { _ = trEngine.Resync(context.Background()) }() })
	btWatcher.SetNotifier(func(text string) {
		go func() {
			if errs := bot.Notify(st, cfg, text); len(errs) > 0 {
				log.Warn("booktracker: не удалось отправить уведомление в telegram", "errors", errs)
			}
		}()
	})
	go btWatcher.Run(ctx)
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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
