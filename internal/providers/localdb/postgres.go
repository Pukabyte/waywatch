package localdb

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// IsPostgres reports whether s is a PostgreSQL connection URL rather than a
// SQLite file path.
func IsPostgres(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://")
}

// pgConfig parses and hardens a DSN. The returned config forces every session
// read-only. Errors never contain the DSN.
func pgConfig(dsn string) (*pgx.ConnConfig, error) {
	dsn = strings.TrimSpace(dsn)
	if !IsPostgres(dsn) {
		return nil, fmt.Errorf("%w: not a PostgreSQL URL", ErrUnavailable)
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" || strings.Trim(u.Path, "/") == "" {
		return nil, fmt.Errorf("%w: the PostgreSQL URL is not valid (expected postgres://user:password@host:5432/database)", ErrUnavailable)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("%w: the PostgreSQL URL could not be parsed", ErrUnavailable)
	}
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["statement_timeout"] = "30000"
	cfg.RuntimeParams["application_name"] = "waywatch"
	cfg.ConnectTimeout = 5 * time.Second
	return cfg, nil
}

// scrub removes the DSN and its password from an error message.
func scrub(msg, dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn != "" {
		msg = strings.ReplaceAll(msg, dsn, "[redacted]")
	}
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok && pw != "" {
			msg = strings.ReplaceAll(msg, pw, "[redacted]")
			msg = strings.ReplaceAll(msg, url.QueryEscape(pw), "[redacted]")
		}
	}
	return msg
}

// OpenPostgres opens a PostgreSQL database for reading only. Every session
// sets default_transaction_read_only=on, a 30s statement timeout and the
// application name "waywatch"; at most two connections are used. Errors are
// wrapped with ErrUnavailable and never contain the DSN or password.
func OpenPostgres(dsn string) (*sql.DB, error) {
	cfg, err := pgConfig(dsn)
	if err != nil {
		return nil, err
	}
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(30 * time.Second)
	db.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, scrub(err.Error(), dsn))
	}
	return db, nil
}

// OpenAny opens value as a PostgreSQL URL or, otherwise, a SQLite file path.
func OpenAny(value string) (*sql.DB, error) {
	if IsPostgres(value) {
		return OpenPostgres(value)
	}
	return Open(value)
}

// RequireTablesPG returns an ErrUnavailable error naming the first table that
// is missing from schema (default "public").
func RequireTablesPG(ctx context.Context, db *sql.DB, schema string, tables ...string) error {
	if schema == "" {
		schema = "public"
	}
	for _, t := range tables {
		var n int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND lower(table_name) = lower($2)`, schema, t).Scan(&n)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if n == 0 {
			return fmt.Errorf("%w: table %q not found (unsupported server version?)", ErrUnavailable, t)
		}
	}
	return nil
}

// RequireColumnsPG checks that schema.table has every named column.
func RequireColumnsPG(ctx context.Context, db *sql.DB, schema, table string, cols ...string) error {
	if schema == "" {
		schema = "public"
	}
	rows, err := db.QueryContext(ctx, `SELECT lower(column_name) FROM information_schema.columns WHERE table_schema = $1 AND lower(table_name) = lower($2)`, schema, table)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		have[n] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	for _, c := range cols {
		if !have[strings.ToLower(c)] {
			return fmt.Errorf("%w: column %s.%s not found (unsupported server version?)", ErrUnavailable, table, c)
		}
	}
	return nil
}

// RedactPostgres returns the URL without its password, e.g.
// postgres://user@host:5432/db. It returns "" if s is not a valid URL.
func RedactPostgres(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" {
		return ""
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
