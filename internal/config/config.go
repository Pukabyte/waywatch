// Package config loads Waywatch runtime configuration from environment
// variables and command-line flags. Flags override environment variables.
package config

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the complete runtime configuration.
type Config struct {
	// Listen is the HTTP listen address, e.g. ":8181".
	Listen string
	// DataDir holds the database, secret key and backups.
	DataDir string
	// LogLevel is debug, info, warn or error.
	LogLevel slog.Level
	// LogFormat is "text" or "json".
	LogFormat string
	// BaseURL is the externally visible URL (optional). Used for links in
	// notifications and for the cookie Secure flag when it starts with https.
	BaseURL string
	// TrustedProxies lists CIDRs whose X-Forwarded-For / X-Forwarded-Proto
	// headers are trusted. Empty means headers are ignored.
	TrustedProxies []*net.IPNet
	// SecureCookies forces the Secure cookie attribute. Defaults to true when
	// BaseURL is https.
	SecureCookies bool
	// PollInterval is the base interval for polling providers that lack push events.
	PollInterval time.Duration
	// MaxConcurrentPolls bounds simultaneous outbound provider requests.
	MaxConcurrentPolls int
	// LibrarySyncInterval is the time between library item syncs of a
	// server; 0 turns the scheduled sync off.
	LibrarySyncInterval time.Duration
	// LibrarySyncSet is true when the interval was set explicitly (variable
	// or flag); otherwise the library job picks 24h for servers that support
	// incremental syncs and 6h for the rest.
	LibrarySyncSet bool
	// LibraryIncrementalInterval is the time between quick library syncs
	// (only items changed since the last one); negative turns them off.
	LibraryIncrementalInterval time.Duration
	// LibraryRemovalInterval is the time between checks for removed items on
	// servers read through their own database; negative turns them off.
	LibraryRemovalInterval time.Duration
	// LibrarySyncWindow limits scheduled complete library passes to a daily
	// span of local time, "HH:MM-HH:MM"; empty means any time.
	LibrarySyncWindow string
	// LibraryPageDelay is the least pause between two library pages (default 500ms).
	LibraryPageDelay time.Duration
	// DatabaseCacheMB is the memory, in MiB, that the database page caches of
	// all connections may use together.
	DatabaseCacheMB int
	// BackupPassphrase encrypts new backups when it is set.
	BackupPassphrase string
	// BackupS3 is the S3 folder every backup is copied to; nothing is copied
	// when URL is empty.
	BackupS3 struct{ URL, Region, AccessKey, SecretKey string }
	// OIDC turns on single sign-on when Issuer is set. CreateRole is the role
	// of accounts made for people who have none; empty makes none.
	OIDC struct{ Issuer, ClientID, ClientSecret, Name, CreateRole string }
	// APIMonitorDir is the folder shared with an external API request collector;
	// empty turns the integration off.
	APIMonitorDir string
	// DevFrontendURL, when set, proxies non-API requests to a Vite dev server.
	DevFrontendURL string
}

// Limits of DatabaseCacheMB. The minimum is a little below what SQLite's own
// default comes to. More than the maximum has no measured use.
const (
	minDatabaseCacheMB     = 16
	defaultDatabaseCacheMB = 64
	maxDatabaseCacheMB     = 1024
)

// DatabasePath returns the SQLite database file path.
func (c *Config) DatabasePath() string { return filepath.Join(c.DataDir, "waywatch.db") }

// SecretKeyPath returns the path of the credential encryption key file.
func (c *Config) SecretKeyPath() string { return filepath.Join(c.DataDir, "secret.key") }

// BackupDir returns the backup directory.
func (c *Config) BackupDir() string { return filepath.Join(c.DataDir, "backups") }

// Load parses environment variables (WAYWATCH_*) and then flags from args.
func Load(args []string) (*Config, error) {
	c := &Config{
		Listen:             env("WAYWATCH_LISTEN", ":8181"),
		DataDir:            env("WAYWATCH_DATA_DIR", defaultDataDir()),
		LogFormat:          env("WAYWATCH_LOG_FORMAT", "text"),
		BaseURL:            env("WAYWATCH_BASE_URL", ""),
		DevFrontendURL:     env("WAYWATCH_DEV_FRONTEND_URL", ""),
		APIMonitorDir:      env("WAYWATCH_API_MONITOR_DIR", ""),
		PollInterval:       10 * time.Second,
		MaxConcurrentPolls: 8,
		DatabaseCacheMB:    defaultDatabaseCacheMB,
		BackupPassphrase:   env("WAYWATCH_BACKUP_PASSPHRASE", ""),
	}
	c.OIDC.Issuer = env("WAYWATCH_OIDC_ISSUER", "")
	c.OIDC.ClientID = env("WAYWATCH_OIDC_CLIENT_ID", "")
	c.OIDC.ClientSecret = env("WAYWATCH_OIDC_CLIENT_SECRET", "")
	c.OIDC.Name = env("WAYWATCH_OIDC_NAME", "single sign-on")
	c.OIDC.CreateRole = env("WAYWATCH_OIDC_CREATE_ROLE", "")
	c.BackupS3.URL = env("WAYWATCH_BACKUP_S3_URL", "")
	c.BackupS3.Region = env("WAYWATCH_BACKUP_S3_REGION", "")
	c.BackupS3.AccessKey = env("WAYWATCH_BACKUP_S3_ACCESS_KEY", "")
	c.BackupS3.SecretKey = env("WAYWATCH_BACKUP_S3_SECRET_KEY", "")
	level := env("WAYWATCH_LOG_LEVEL", "info")
	proxies := env("WAYWATCH_TRUSTED_PROXIES", "")
	secure := env("WAYWATCH_SECURE_COOKIES", "")
	if v := os.Getenv("WAYWATCH_POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_POLL_INTERVAL: %w", err)
		}
		c.PollInterval = d
	}
	if v := os.Getenv("WAYWATCH_MAX_CONCURRENT_POLLS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_MAX_CONCURRENT_POLLS: %w", err)
		}
		c.MaxConcurrentPolls = n
	}
	if v := os.Getenv("WAYWATCH_DB_CACHE_MB"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_DB_CACHE_MB: %w", err)
		}
		c.DatabaseCacheMB = n
	}
	c.LibrarySyncInterval = 6 * time.Hour
	if v := os.Getenv("WAYWATCH_LIBRARY_SYNC_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_LIBRARY_SYNC_INTERVAL: %w", err)
		}
		c.LibrarySyncInterval = d
		c.LibrarySyncSet = true
	}
	c.LibraryIncrementalInterval = 15 * time.Minute
	if v := os.Getenv("WAYWATCH_LIBRARY_INCREMENTAL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_LIBRARY_INCREMENTAL_INTERVAL: %w", err)
		}
		c.LibraryIncrementalInterval = d
	}
	c.LibrarySyncWindow = os.Getenv("WAYWATCH_LIBRARY_SYNC_WINDOW")
	c.LibraryPageDelay = 500 * time.Millisecond
	if v := os.Getenv("WAYWATCH_LIBRARY_PAGE_DELAY"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_LIBRARY_PAGE_DELAY: %w", err)
		}
		c.LibraryPageDelay = d
	}
	c.LibraryRemovalInterval = time.Hour
	if v := os.Getenv("WAYWATCH_LIBRARY_REMOVAL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_LIBRARY_REMOVAL_INTERVAL: %w", err)
		}
		c.LibraryRemovalInterval = d
	}

	fs := flag.NewFlagSet("waywatch", flag.ContinueOnError)
	fs.StringVar(&c.Listen, "listen", c.Listen, "HTTP listen address")
	fs.StringVar(&c.DataDir, "data-dir", c.DataDir, "directory for the database and secrets")
	fs.StringVar(&level, "log-level", level, "log level: debug, info, warn, error")
	fs.StringVar(&c.LogFormat, "log-format", c.LogFormat, "log format: text or json")
	fs.StringVar(&c.BaseURL, "base-url", c.BaseURL, "external base URL, e.g. https://waywatch.example.com")
	fs.StringVar(&proxies, "trusted-proxies", proxies, "comma-separated CIDRs of trusted reverse proxies")
	fs.DurationVar(&c.PollInterval, "poll-interval", c.PollInterval, "base provider polling interval")
	fs.IntVar(&c.MaxConcurrentPolls, "max-concurrent-polls", c.MaxConcurrentPolls, "maximum simultaneous provider requests")
	fs.IntVar(&c.DatabaseCacheMB, "db-cache-mb", c.DatabaseCacheMB, "memory for the database cache in MB, shared by all connections (16 to 1024)")
	fs.DurationVar(&c.LibrarySyncInterval, "library-sync-interval", c.LibrarySyncInterval, "time between library item syncs of a server (0 = off)")
	fs.StringVar(&c.DevFrontendURL, "dev-frontend-url", c.DevFrontendURL, "development only: proxy UI requests to this Vite dev server")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "library-sync-interval" {
			c.LibrarySyncSet = true
		}
	})

	switch strings.ToLower(level) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info", "":
		c.LogLevel = slog.LevelInfo
	case "warn", "warning":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		return nil, fmt.Errorf("unknown log level %q", level)
	}
	if c.LogFormat != "text" && c.LogFormat != "json" {
		return nil, fmt.Errorf("unknown log format %q", c.LogFormat)
	}
	for _, p := range strings.Split(proxies, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.Contains(p, "/") {
			if strings.Contains(p, ":") {
				p += "/128"
			} else {
				p += "/32"
			}
		}
		_, n, err := net.ParseCIDR(p)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", p, err)
		}
		c.TrustedProxies = append(c.TrustedProxies, n)
	}
	c.SecureCookies = strings.HasPrefix(strings.ToLower(c.BaseURL), "https://")
	if secure != "" {
		b, err := strconv.ParseBool(secure)
		if err != nil {
			return nil, fmt.Errorf("WAYWATCH_SECURE_COOKIES: %w", err)
		}
		c.SecureCookies = b
	}
	if c.OIDC.Issuer != "" && (c.OIDC.ClientID == "" || c.BaseURL == "") {
		return nil, errors.New("WAYWATCH_OIDC_ISSUER also needs WAYWATCH_OIDC_CLIENT_ID and WAYWATCH_BASE_URL")
	}
	if c.PollInterval < 2*time.Second {
		return nil, errors.New("poll interval must be at least 2s")
	}
	if c.MaxConcurrentPolls < 1 {
		return nil, errors.New("max concurrent polls must be at least 1")
	}
	if c.DatabaseCacheMB < minDatabaseCacheMB || c.DatabaseCacheMB > maxDatabaseCacheMB {
		return nil, fmt.Errorf("database cache must be between %d and %d MB", minDatabaseCacheMB, maxDatabaseCacheMB)
	}
	if c.LibrarySyncInterval != 0 && c.LibrarySyncInterval < 15*time.Minute {
		return nil, errors.New("library sync interval must be 0 (off) or at least 15m")
	}
	if c.LibraryIncrementalInterval > 0 && c.LibraryIncrementalInterval < time.Minute {
		return nil, errors.New("library incremental interval must be negative (off) or at least 1m")
	}
	if c.LibraryRemovalInterval >= 0 && c.LibraryRemovalInterval < 15*time.Minute {
		return nil, errors.New("library removal check interval must be negative (off) or at least 15m")
	}
	if c.LibraryPageDelay < 0 {
		return nil, errors.New("library page delay must not be negative")
	}
	if c.DataDir == "" {
		return nil, errors.New("data directory must be set")
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func defaultDataDir() string {
	// Containers mount /data; elsewhere use ./data next to the working directory.
	if st, err := os.Stat("/data"); err == nil && st.IsDir() {
		return "/data"
	}
	return "data"
}
