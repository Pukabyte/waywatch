package library

import (
	"context"
	"database/sql"

	"github.com/TaakoOfficial/waywatch/internal/retention"
)

func init() {
	retention.Register(retention.Policy{
		Key:   "library_item_events",
		Label: "Library additions and removals",
		Description: "The history of items added to and removed from libraries, found by the library sync. " +
			"The \"new media added\" notification and recently added lists do not depend on old entries.",
		Group:  "Library",
		Unit:   "entries",
		Table:  "library_item_events",
		Column: "ts",
	})
	retention.Register(retention.Policy{
		Key:   "library_removed_items",
		Label: "Removed library items",
		Description: "Items that are no longer on a media server. They are kept so that their plays still show their format, genres and " +
			"cast; present items are never pruned. If a pruned item comes back it is announced again as new.",
		Group:       "Library",
		Unit:        "items",
		DefaultDays: 365,
		Count: func(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
			var n int64
			err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL AND removed_at < ?`, cutoff).Scan(&n)
			return n, err
		},
		Prune: func(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
			res, err := db.ExecContext(ctx, `DELETE FROM library_items WHERE id IN (SELECT id FROM library_items
				WHERE removed_at IS NOT NULL AND removed_at < ? LIMIT ?)`, cutoff, limit)
			if err != nil {
				return 0, err
			}
			return res.RowsAffected()
		},
	})
}
