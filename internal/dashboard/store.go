package dashboard

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// defaultKey is the settings row holding the administrator's default layout.
const defaultKey = "dashboard.default_layout"

// Source says where a resolved layout came from.
const (
	SourceAccount = "account" // the account saved its own layout
	SourceDefault = "default" // the administrator's default
	SourceBuiltin = "builtin" // neither: the UI's built-in layout
)

// Resolved is the layout an account sees.
type Resolved struct {
	// Layout is nil when Source is SourceBuiltin.
	Layout    *Layout `json:"layout"`
	Source    string  `json:"source"`
	UpdatedAt *int64  `json:"updated_at"`
	// HasDefault reports whether an administrator default is set.
	HasDefault bool `json:"has_default"`
}

// Store reads and writes layouts.
type Store struct {
	db  *database.DB
	log *slog.Logger
}

// NewStore returns a store on db. log may be nil.
func NewStore(db *database.DB, log *slog.Logger) *Store {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Store{db: db, log: log}
}

// Resolve returns the account's layout, falling back to the default.
//
// A stored layout that no longer validates (a widget type removed by an
// upgrade, say) is skipped as if it were absent, so the dashboard never
// fails to load because of an old preference.
func (s *Store) Resolve(ctx context.Context, accountID int64) (Resolved, error) {
	def, defAt, err := s.readDefault(ctx)
	if err != nil {
		return Resolved{}, err
	}
	out := Resolved{Source: SourceBuiltin, HasDefault: def != nil}
	var raw string
	var at int64
	err = s.db.R.QueryRowContext(ctx, `SELECT layout, updated_at FROM dashboard_layouts WHERE account_id=?`, accountID).Scan(&raw, &at)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return Resolved{}, err
	default:
		l, perr := Parse([]byte(raw))
		if perr == nil {
			out.Layout, out.Source, out.UpdatedAt = &l, SourceAccount, &at
			return out, nil
		}
		s.log.Warn("ignoring a stored dashboard layout that no longer validates", "account_id", accountID, "err", perr)
	}
	if def != nil {
		out.Layout, out.Source, out.UpdatedAt = def, SourceDefault, &defAt
	}
	return out, nil
}

// Save stores the account's layout.
func (s *Store) Save(ctx context.Context, accountID int64, l Layout) error {
	b, err := l.Encode()
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO dashboard_layouts(account_id, layout, updated_at) VALUES(?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET layout=excluded.layout, updated_at=excluded.updated_at`,
		accountID, string(b), database.NowMS())
	return err
}

// Delete removes the account's layout so it sees the default again. It
// reports whether there was one.
func (s *Store) Delete(ctx context.Context, accountID int64) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM dashboard_layouts WHERE account_id=?`, accountID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SaveDefault stores the layout every account without its own one sees.
func (s *Store) SaveDefault(ctx context.Context, l Layout) error {
	b, err := l.Encode()
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, defaultKey, string(b), database.NowMS())
	return err
}

// DeleteDefault removes the administrator default; accounts without their
// own layout see the built-in one again. It reports whether one was set.
func (s *Store) DeleteDefault(ctx context.Context) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, defaultKey)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) readDefault(ctx context.Context) (*Layout, int64, error) {
	var raw string
	var at int64
	err := s.db.R.QueryRowContext(ctx, `SELECT value, updated_at FROM settings WHERE key=?`, defaultKey).Scan(&raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	l, err := Parse([]byte(raw))
	if err != nil {
		s.log.Warn("ignoring a stored default dashboard layout that no longer validates", "err", err)
		return nil, 0, nil
	}
	return &l, at, nil
}
