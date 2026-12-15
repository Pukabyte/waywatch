// Command waywatch runs the Waywatch server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // IANA zones for analytics bucketing even in minimal images

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/api"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/metrics"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/all" // register adapters
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/web"
)

// Set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		os.Exit(restore(os.Args[2:]))
	}
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("waywatch", version)
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "waywatch:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	var h slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if cfg.LogFormat == "json" {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	log := slog.New(h)
	slog.SetDefault(log)
	started := time.Now()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return fmt.Errorf("data directory: %w", err)
	}
	db, err := database.Open(ctx, cfg.DatabasePath())
	if err != nil {
		return err
	}
	defer db.Close()
	box, err := security.LoadOrCreateSecretBox(cfg.SecretKeyPath())
	if err != nil {
		return err
	}

	hub := events.NewHub()
	authSvc := auth.NewService(db, box)
	srvStore := servers.NewStore(db, box)
	srvStore.Version = version
	tracker := sessions.NewTracker(srvStore, sessions.NewStore(db), hub, log, sessions.DefaultConfig(), cfg.PollInterval, cfg.MaxConcurrentPolls)

	backups := backup.New(db, cfg.BackupDir())
	notifier := notify.NewService(db, box, hub, srvStore, log, notify.Options{})
	intStore := integrations.NewStore(db, box)
	intStore.UserAgent = "Waywatch/" + version
	intManager := integrations.NewManager(intStore, hub, log, integrations.Options{})
	collector := metrics.New(metrics.Options{DB: db, Servers: srvStore, Tracker: tracker, Integrations: intStore, Log: log,
		Version: version, StartedAt: started, DBPath: cfg.DatabasePath()})

	ui, err := web.Handler(cfg.DevFrontendURL)
	if err != nil {
		return err
	}
	handler := api.New(api.Deps{Config: cfg, DB: db, Auth: authSvc, Analytics: analytics.New(db), Backups: backups, Servers: srvStore, Tracker: tracker, Hub: hub, Notify: notifier, Log: log,
		Version: version, UI: ui, StartedAt: started, Integrations: intManager, Metrics: collector})

	workCtx, cancelWork := context.WithCancel(context.Background())
	// The notifier subscribes to the hub before the tracker publishes.
	if err := notifier.Start(workCtx); err != nil {
		cancelWork()
		return err
	}
	if err := tracker.Start(workCtx); err != nil {
		cancelWork()
		notifier.Wait()
		return err
	}
	// Integrations start one worker per enabled integration (none when all are disabled).
	if err := intManager.Start(workCtx); err != nil {
		cancelWork()
		tracker.Wait()
		notifier.Wait()
		return err
	}
	go housekeeping(workCtx, log, authSvc)
	go backups.Schedule(workCtx, 24*time.Hour, func(err error) { log.Error("automatic backup failed", "err", err) })

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		// No WriteTimeout: the SSE stream is long-lived; handlers bound their own work.
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("waywatch started", "version", version, "listen", cfg.Listen, "data_dir", cfg.DataDir,
			"startup_ms", time.Since(started).Milliseconds())
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		cancelWork()
		tracker.Wait()
		intManager.Wait()
		notifier.Wait()
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		cancelWork()
		tracker.Wait()
		intManager.Wait()
		notifier.Wait()
	}
	log.Info("stopped")
	return nil
}

func housekeeping(ctx context.Context, log *slog.Logger, a *auth.Service) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.PurgeExpiredSessions(ctx); err != nil {
				log.Warn("purge sessions", "err", err)
			}
		}
	}
}

// healthcheck is used by the container HEALTHCHECK (no curl in the image).
func healthcheck() int {
	addr := os.Getenv("WAYWATCH_LISTEN")
	if addr == "" {
		addr = ":8181"
	}
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return 1
	}
	return 0
}

// restore replaces the database with a backup. Waywatch must be stopped.
func restore(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: waywatch restore <backup-file> [--data-dir DIR]\nStop Waywatch first.")
		return 2
	}
	cfg, err := config.Load(args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	kept, err := backup.Restore(context.Background(), args[0], cfg.DatabasePath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "restore failed:", err)
		return 1
	}
	fmt.Println("Restored", args[0], "into", cfg.DatabasePath())
	if kept != "" {
		fmt.Println("The previous database was kept as", kept)
	}
	return 0
}
