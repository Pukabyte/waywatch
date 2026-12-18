package rollups

import (
	"context"
	"database/sql"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// searchBatch is how many queued plays one transaction adds to the history
// search index. The index writes one segment per statement, so a batch costs
// little more than a single play.
const searchBatch = 5000

// IndexSearch moves the plays queued in plays_search_queue into the history
// search index, in batches of searchBatch, and returns how many it moved.
// Searches read the queue too, so this only makes them faster.
func IndexSearch(ctx context.Context, db *database.DB) (int, error) {
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int64
		err := db.Tx(ctx, func(tx *sql.Tx) error {
			var last sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT MAX(id) FROM (SELECT id FROM plays_search_queue ORDER BY id LIMIT ?)`, searchBatch).Scan(&last); err != nil {
				return err
			}
			if !last.Valid {
				return nil
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO plays_search(rowid, title, series_title, user_name, device_name)
				SELECT p.id, p.title, p.series_title, p.user_name, p.device_name
				FROM plays_search_queue q JOIN plays p ON p.id = q.id WHERE q.id <= ?`, last.Int64); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM plays_search_queue WHERE id <= ?`, last.Int64)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		total += int(n)
		if err != nil || n == 0 {
			return total, err
		}
	}
}
