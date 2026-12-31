// Command waywatch runs the Waywatch server.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // IANA zones for analytics bucketing even in minimal images

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/api"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/imports"
	"github.com/TaakoOfficial/waywatch/internal/incidents"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/library"
	"github.com/TaakoOfficial/waywatch/internal/metrics"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/people"
	"github.com/TaakoOfficial/waywatch/internal/privacy"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/all" // register adapters
	"github.com/TaakoOfficial/waywatch/internal/reports"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/rollups"
	"github.com/TaakoOfficial/waywatch/internal/rules"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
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
	if len(os.Args) > 1 && os.Args[1] == "recover-account" {
		os.Exit(recoverAccount(os.Args[2:]))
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

// checkWritable says what to do when the data directory belongs to someone
// else, as a folder made by the host does on a first start in a container.
// SQLite alone would only report that it cannot open the database file.
func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("cannot write to the data directory %s: %w\n"+
			"Waywatch runs as user %d. Give that user the folder and start again; with Docker, on the host:\n"+
			"  sudo chown -R %d:%d <the folder mounted at %s>", dir, err, os.Getuid(), os.Getuid(), os.Getgid(), dir)
	}
	_ = f.Close()
	return os.Remove(f.Name())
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
	if err := checkWritable(cfg.DataDir); err != nil {
		return err
	}
	db, err := database.Open(ctx, cfg.DatabasePath(), database.WithCache(cfg.DatabaseCacheMB))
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
	privacySvc := privacy.New(db)
	sessStore := sessions.NewStore(db)
	sessStore.AddressFilter = privacySvc.IngestAddress // IP storage setting
	autoLink := people.AutoLinkJob(db, log)
	sessStore.AfterUserSync = autoLink
	sessStore.SyncEmails = people.EmailSyncJob(db, log)
	tracker := sessions.NewTracker(srvStore, sessStore, hub, log, sessions.DefaultConfig(), cfg.PollInterval, cfg.MaxConcurrentPolls)
	retentionMgr := retention.NewManager(db, log)

	backups := backup.New(db, cfg.BackupDir())
	backups.Passphrase = cfg.BackupPassphrase
	if n := len(cfg.BackupPassphrase); n > 0 && n < backup.MinPassphrase {
		return fmt.Errorf("WAYWATCH_BACKUP_PASSPHRASE must have at least %d characters", backup.MinPassphrase)
	}
	if b := cfg.BackupS3; b.URL != "" {
		if backups.Offsite, err = backup.NewS3(b.URL, b.Region, b.AccessKey, b.SecretKey); err != nil {
			return fmt.Errorf("WAYWATCH_BACKUP_S3_*: %w", err)
		}
		backups.OnUploadError = func(err error) { log.Error("copying a backup to the S3 storage failed", "err", err) }
		if cfg.BackupPassphrase == "" {
			log.Warn("backups are copied to the S3 storage without encryption; set WAYWATCH_BACKUP_PASSPHRASE to encrypt them")
		}
	}
	incidentSvc := incidents.NewService(db, hub, srvStore, log, incidents.Options{})
	diagSvc := diagnostics.NewService(db, hub, srvStore, log, version, diagnostics.Options{})
	notifier := notify.NewService(db, box, hub, srvStore, log, notify.Options{Maintenance: incidentSvc})
	an := analytics.New(db)
	rollupWorker := rollups.NewWorker(db, log, 0) // keeps the statistics rollups up to date
	shortPlays := shortplays.New(db, log)
	reporter := reports.New(db, an, srvStore, tracker, notifier, log, reports.Options{})
	syncWindow, err := library.ParseWindow(cfg.LibrarySyncWindow)
	if err != nil {
		return fmt.Errorf("WAYWATCH_LIBRARY_SYNC_WINDOW: %w", err)
	}
	librarySvc := library.New(db, srvStore, tracker, hub, log, library.Options{Interval: libraryInterval(cfg), IncrementalInterval: cfg.LibraryIncrementalInterval,
		RemovalInterval: cfg.LibraryRemovalInterval, Window: syncWindow, PageDelay: cfg.LibraryPageDelay})
	tracker.OnLibraryChanged(librarySvc.NotifyLibraryChanged)
	reporter.UseLibrary(librarySvc)
	intStore := integrations.NewStore(db, box)
	intStore.UserAgent = "Waywatch/" + version
	intManager := integrations.NewManager(intStore, hub, log, integrations.Options{})
	collector := metrics.New(metrics.Options{DB: db, Servers: srvStore, Tracker: tracker, Integrations: intStore, Log: log,
		Version: version, StartedAt: started, DBPath: cfg.DatabasePath()})
	ruleEngine := rules.New(db, hub, tracker, srvStore, notifier, authSvc, log, rules.Options{})
	importer := imports.NewService(db, srvStore, cfg.DataDir, log)
	importer.UseTracker(tracker)
	importer.AddressFilter = privacySvc.IngestAddress // IP storage setting
	infraSvc := infra.New(db, hub, log)
	ruleEngine.UseInfra(infraSvc) // host metrics and probe status for infrastructure rules
	notifier.UseInfra(infraSvc)   // agent and probe states changed while stopped
	diagSvc.UseProbes(infraSvc)   // regional rows in endpoint comparisons
	ruleEngine.UseCDN(diagSvc)    // endpoint comparisons for the cdn_degraded condition

	ui, err := web.Handler(cfg.DevFrontendURL)
	if err != nil {
		return err
	}
	handler := api.New(api.Deps{Config: cfg, DB: db, Auth: authSvc, Analytics: an, Reports: reporter, Backups: backups, Servers: srvStore, Tracker: tracker, Hub: hub, Notify: notifier, Rules: ruleEngine, Log: log,
		Privacy: privacySvc, Retention: retentionMgr, Version: version, UI: ui, StartedAt: started, Integrations: intManager, Metrics: collector,
		Incidents: incidentSvc, Diagnostics: diagSvc, Imports: importer, Infra: infraSvc, Library: librarySvc, ShortPlays: shortPlays})

	workCtx, cancelWork := context.WithCancel(context.Background())
	// stopWork cancels every background worker and waits for them, producers
	// first so the notifier drains last. Waiting on a worker that never
	// started returns at once.
	stopWork := func() {
		cancelWork()
		intManager.Wait()
		reporter.Wait()
		librarySvc.Wait()
		tracker.Wait()
		ruleEngine.Wait()
		diagSvc.Wait()
		incidentSvc.Wait()
		importer.Wait()
		infraSvc.Wait()
		shortPlays.Wait()
		rollupWorker.Wait()
		notifier.Wait()
	}
	// The notifier, incidents, diagnostics and rule engine subscribe to the hub before the tracker publishes.
	for _, start := range []func(context.Context) error{
		notifier.Start, incidentSvc.Start,
		func(ctx context.Context) error { diagSvc.Start(ctx); return nil },
		func(ctx context.Context) error { autoLink(ctx); return nil }, // backfill: link accounts that already exist
		ruleEngine.Start, tracker.Start, reporter.Start, librarySvc.Start,
		// Integrations start one worker per enabled integration (none when all are disabled).
		intManager.Start,
		importer.Start,
		func(ctx context.Context) error { infraSvc.Start(ctx); return nil },
		shortPlays.Start,
		rollupWorker.Start,
	} {
		if err := start(workCtx); err != nil {
			stopWork()
			return err
		}
	}
	go housekeeping(workCtx, log, authSvc)
	go retentionMgr.Schedule(workCtx, 15*time.Minute, 24*time.Hour)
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
		stopWork()
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		stopWork()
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
	kept, err := backup.Restore(context.Background(), args[0], cfg.DatabasePath(), cfg.BackupPassphrase)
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

// recoverAccount gives an account that can no longer sign in a new random
// password. It needs access to the data directory, so it can only be run on
// the host, and works whether or not Waywatch is running.
func recoverAccount(args []string) int {
	usage := "usage: waywatch recover-account <username> [--remove-2fa] [--data-dir DIR]"
	var username string
	var remove2FA bool
	var rest []string
	for _, a := range args {
		switch {
		case a == "--remove-2fa":
			remove2FA = true
		case username == "" && !strings.HasPrefix(a, "-") && len(rest) == 0:
			username = a
		default:
			rest = append(rest, a)
		}
	}
	if username == "" {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	cfg, err := config.Load(rest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if _, err := os.Stat(cfg.DatabasePath()); err != nil {
		fmt.Fprintln(os.Stderr, "no Waywatch database at", cfg.DatabasePath(), "(check --data-dir)")
		return 1
	}
	ctx := context.Background()
	db, err := database.Open(ctx, cfg.DatabasePath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "open database:", err)
		return 1
	}
	defer db.Close()
	// Recovery needs no encryption key, so none is loaded (or created).
	pw, err := auth.NewService(db, nil).RecoverAccount(ctx, username, remove2FA)
	if err != nil {
		fmt.Fprintln(os.Stderr, "recover-account:", err)
		return 1
	}
	fmt.Println("New password for", username+":", pw)
	fmt.Println("The account is unlocked, enabled and signed out everywhere. Sign in and change this password.")
	if remove2FA {
		fmt.Println("Two-factor sign-in was removed; set it up again under Settings.")
	}
	return 0
}

// libraryInterval is the interval between complete library syncs: an explicit
// setting (0 = off) or 0 to let the library job choose by adapter.
func libraryInterval(cfg *config.Config) time.Duration {
	if !cfg.LibrarySyncSet {
		return 0
	}
	return cmp.Or(cfg.LibrarySyncInterval, -1)
}
