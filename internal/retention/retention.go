// Package retention decides how long Waywatch keeps each kind of stored data
// and prunes what has expired.
//
// Every kind of data with a retention period is described by a Policy in a
// process-wide registry. The built-in policies (playback history, event
// timelines, IP addresses, reachability checks, library snapshots, the audit
// log, notifications and sign-in sessions) are registered by this package.
// Other modules register their own from an init function:
//
//	func init() {
//		retention.Register(retention.Policy{
//			Key:         "incidents",
//			Label:       "Incidents",
//			Description: "Resolved incidents and their timelines.",
//			Group:       "Monitoring",
//			DefaultDays: 0, // keep forever
//			Table:       "incidents",
//			Column:      "resolved_at", // Unix milliseconds
//			Where:       "resolved_at IS NOT NULL",
//		})
//	}
//
// A module that prunes its own data on a finer schedule than the daily job
// (and whose period therefore cannot be changed) registers a Fixed policy
// with OwnerPrunes set, so the period is still listed for administrators.
//
// A Manager stores the administrator's choices in the settings table,
// previews what a change would delete, refuses to shorten a period that
// would delete rows unless the change is confirmed, and runs the pruning job
// in small batches so the single database writer is never held for long.
package retention

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sync"
)

// DayMS is one day in milliseconds.
const DayMS int64 = 24 * 60 * 60 * 1000

// CountFunc reports how many rows pruning with cutoff (Unix ms; rows older
// than it expire) would affect. It runs on the read-only pool.
type CountFunc func(ctx context.Context, db *sql.DB, cutoff int64) (int64, error)

// PruneFunc prunes at most limit rows older than cutoff and returns how many
// it affected. It runs on the writer and is called repeatedly until it
// returns fewer than limit, so each call should be one short statement.
type PruneFunc func(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error)

// Policy describes how long one kind of data is kept.
type Policy struct {
	// Key is a stable identifier stored in the settings (lowercase, digits, _ and .).
	Key string
	// Label and Description are shown in the settings UI.
	Label       string
	Description string
	// Group clusters related policies in the UI, e.g. "History", "Privacy".
	Group string
	// Unit names what Count counts, e.g. "plays" or "rows" (default "rows").
	Unit string
	// Action is "delete" (rows are removed, the default) or "clear" (a
	// column is blanked and the row is kept).
	Action string
	// DefaultDays applies until an administrator chooses a value. 0 keeps
	// the data forever.
	DefaultDays int
	// MinDays is the shortest period an administrator may choose (default 1).
	MinDays int
	// MaxDays, when set, is the longest period: the owning module enforces it
	// on its own, so "forever" cannot be chosen.
	MaxDays int
	// Fixed policies are shown for completeness but cannot be changed.
	Fixed bool
	// Note is extra information shown with the policy.
	Note string
	// OwnerPrunes marks a Fixed policy whose data the owning module prunes
	// on its own, finer schedule (for example hourly working buffers). The
	// registry lists it so administrators can see it, but the retention job
	// never prunes it and nothing is reported as due. Such a policy sets
	// none of Table, Count and Prune, and its Note should say who prunes it.
	OwnerPrunes bool

	// Simple age-based policies set Table and Column instead of Count and
	// Prune: rows of Table whose Column (Unix ms) is older than the cutoff
	// are deleted. Where, if set, is an extra SQL condition. The table must
	// have a rowid. Identifiers are validated; Where is trusted code.
	Table, Column, Where string

	Count CountFunc
	Prune PruneFunc
}

var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
var policyKey = regexp.MustCompile(`^[a-z][a-z0-9_.]*$`)

var (
	regMu    sync.RWMutex
	registry = map[string]Policy{}
	order    []string
)

// Register adds a policy to the registry. It panics on an invalid or
// duplicate policy, which is a programming error.
func Register(p Policy) {
	if !policyKey.MatchString(p.Key) || len(p.Key) > 64 {
		panic(fmt.Sprintf("retention: invalid policy key %q", p.Key))
	}
	if p.Label == "" {
		panic("retention: policy " + p.Key + " needs a label")
	}
	if p.MinDays <= 0 {
		p.MinDays = 1
	}
	if p.DefaultDays < 0 || (p.DefaultDays > 0 && p.DefaultDays < p.MinDays) ||
		(p.MaxDays > 0 && (p.DefaultDays == 0 || p.DefaultDays > p.MaxDays || p.MaxDays < p.MinDays)) {
		panic("retention: policy " + p.Key + " has inconsistent day limits")
	}
	if p.Unit == "" {
		p.Unit = "rows"
	}
	switch p.Action {
	case "":
		p.Action = "delete"
	case "delete", "clear":
	default:
		panic("retention: policy " + p.Key + " has unknown action " + p.Action)
	}
	if p.OwnerPrunes {
		if !p.Fixed || p.DefaultDays == 0 || p.Table != "" || p.Count != nil || p.Prune != nil {
			panic("retention: owner-pruned policy " + p.Key + " must be Fixed with a period and no Table, Count or Prune")
		}
	} else if p.Table != "" {
		if p.Count != nil || p.Prune != nil {
			panic("retention: policy " + p.Key + " sets both Table and custom functions")
		}
		if !identifier.MatchString(p.Table) || !identifier.MatchString(p.Column) {
			panic("retention: policy " + p.Key + " has an invalid table or column name")
		}
		p.Count, p.Prune = olderThan(p.Table, p.Column, p.Where)
	}
	if !p.OwnerPrunes && (p.Count == nil || p.Prune == nil) {
		panic("retention: policy " + p.Key + " needs Count and Prune (or Table and Column)")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := registry[p.Key]; dup {
		panic("retention: duplicate policy " + p.Key)
	}
	registry[p.Key] = p
	order = append(order, p.Key)
}

// Policies returns every registered policy in registration order.
func Policies() []Policy {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Policy, 0, len(order))
	for _, k := range order {
		out = append(out, registry[k])
	}
	return out
}

// Lookup returns the policy registered under key.
func Lookup(key string) (Policy, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	p, ok := registry[key]
	return p, ok
}

// olderThan builds Count and Prune for a simple age-based policy.
func olderThan(table, column, where string) (CountFunc, PruneFunc) {
	cond := column + " < ?"
	if where != "" {
		cond += " AND (" + where + ")"
	}
	countQ := `SELECT COUNT(*) FROM ` + table + ` WHERE ` + cond
	pruneQ := `DELETE FROM ` + table + ` WHERE rowid IN (SELECT rowid FROM ` + table + ` WHERE ` + cond + ` LIMIT ?)`
	count := func(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
		var n int64
		err := db.QueryRowContext(ctx, countQ, cutoff).Scan(&n)
		return n, err
	}
	prune := func(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
		return execCount(ctx, db, pruneQ, cutoff, limit)
	}
	return count, prune
}

// execCount runs a statement and returns the number of rows it changed.
func execCount(ctx context.Context, db *sql.DB, q string, args ...any) (int64, error) {
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
