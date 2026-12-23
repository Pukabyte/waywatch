package itemtags

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// One transaction of Convert moves about this many rows: more on a fast disk
// and fewer on a slow one, so that it holds the writer for about convertTime.
const (
	minConvertBatch = 200
	maxConvertBatch = 10_000
	convertTime     = 60 * time.Millisecond
)

// Convert moves the rows of library_item_tags to the new tables, in batches
// of whole items, and returns how many rows it moved. Moved rows are deleted
// in the same transaction, so it resumes where it stopped after a restart.
// It rests as long as it works, leaving the writer to others half the time.
func Convert(ctx context.Context, db *database.DB) (int64, error) {
	var total int64
	for batch := 1000; ; {
		n, took, err := convertOnce(ctx, db, batch)
		total += n
		if err != nil || n == 0 {
			return total, err
		}
		batch = nextBatch(batch, took)
		if err := sleep(ctx, max(took, 10*time.Millisecond)); err != nil {
			return total, err
		}
	}
}

func nextBatch(batch int, took time.Duration) int {
	switch {
	case took > convertTime*3/2:
		batch /= 2
	case took < convertTime/2:
		batch *= 2
	}
	return min(max(batch, minConvertBatch), maxConvertBatch)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// convertOnce moves the items with the lowest ids, at least batch rows if
// there are that many, and returns how many rows it moved and how long it
// held the writer.
func convertOnce(ctx context.Context, db *database.DB, batch int) (int64, time.Duration, error) {
	// An unknown kind becomes NULL, which the new tables refuse, so a row
	// that cannot be moved stops the conversion instead of being lost.
	const kind = `CASE o.kind WHEN 'genre' THEN 1 WHEN 'actor' THEN 0 END`
	var moved int64
	var start time.Time
	err := db.Tx(ctx, func(tx *sql.Tx) error {
		start = time.Now()
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(item_id) FROM (SELECT item_id FROM library_item_tags ORDER BY item_id LIMIT ?)`, batch).Scan(&last); err != nil {
			return err
		}
		if !last.Valid {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_names(kind,name) SELECT DISTINCT `+kind+`, o.name FROM library_item_tags o
			WHERE o.item_id<=? ON CONFLICT(kind,name) DO UPDATE SET unused=0 WHERE unused<>0`, last.Int64); err != nil {
			return err
		}
		// LEFT JOIN: a name not found would be NULL and refused as well.
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_item_names(item_id,kind,name_id) SELECT o.item_id, `+kind+`, n.id
			FROM library_item_tags o LEFT JOIN library_names n ON n.kind=`+kind+` AND n.name=o.name WHERE o.item_id<=?`, last.Int64); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM library_item_tags WHERE item_id<=?`, last.Int64)
		if err != nil {
			return err
		}
		moved, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return moved, time.Since(start), nil
}

// isPending reports whether library_item_tags still has rows to move.
func isPending(ctx context.Context, db *database.DB) (bool, error) {
	var p bool
	err := db.R.QueryRowContext(ctx, `SELECT EXISTS `+pending).Scan(&p)
	return p, err
}

// pruneItems is how many item ids one read of Prune covers, and pruneNames
// how many names one of its transactions changes.
const (
	pruneItems = 10_000
	pruneNames = 500
)

// Prune deletes names no item has any more, and returns how many. An item
// that changes or goes leaves its names behind, because finding out whether
// another item has them means reading every item's names. Prune does that,
// in short reads.
//
// An item may get a name just after its part was read, so a name is only
// marked the first time it is found unused, and deleted by a later run that
// finds it unused again. Giving an item a marked name clears the mark, and
// marks are read before the items, so a name in use is never deleted.
func Prune(ctx context.Context, db *database.DB) (int64, error) {
	if p, err := isPending(ctx, db); err != nil || p {
		return 0, err
	}
	const unknown, unused, used = 0, 1, 2
	var top int64
	if err := db.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM library_names`).Scan(&top); err != nil {
		return 0, err
	}
	state := make([]uint8, top+1) // by name id; unknown: no such name
	each := func(q string, args []any, fn func(id int64, marked bool)) error {
		rows, err := db.R.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var marked bool
			if err := rows.Scan(&id, &marked); err != nil {
				return err
			}
			if id >= 0 && id <= top {
				fn(id, marked)
			}
		}
		return rows.Err()
	}
	marked := map[int64]bool{}
	if err := each(`SELECT id, unused FROM library_names WHERE id<=?`, []any{top}, func(id int64, m bool) {
		state[id] = unused
		if m {
			marked[id] = true
		}
	}); err != nil {
		return 0, err
	}
	for from := int64(0); ; {
		var next sql.NullInt64
		if err := db.R.QueryRowContext(ctx, `SELECT MIN(item_id) FROM library_item_names WHERE item_id>=?`, from).Scan(&next); err != nil {
			return 0, err
		}
		if !next.Valid {
			break
		}
		from = next.Int64 + pruneItems
		if err := each(`SELECT DISTINCT name_id, 0 FROM library_item_names WHERE item_id>=? AND item_id<?`, []any{next.Int64, from},
			func(id int64, _ bool) { state[id] = used }); err != nil {
			return 0, err
		}
	}
	var deleted int64
	var ids []int64
	flush := func() error {
		if len(ids) == 0 {
			return nil
		}
		err := db.Tx(ctx, func(tx *sql.Tx) error {
			for _, id := range ids {
				if !marked[id] {
					if _, err := tx.ExecContext(ctx, `UPDATE library_names SET unused=1 WHERE id=?`, id); err != nil {
						return err
					}
					continue
				}
				res, err := tx.ExecContext(ctx, `DELETE FROM library_names WHERE id=? AND unused=1`, id)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				deleted += n
			}
			return nil
		})
		ids = ids[:0]
		return err
	}
	for id, s := range state {
		if s != unused {
			continue
		}
		if ids = append(ids, int64(id)); len(ids) == pruneNames {
			if err := flush(); err != nil {
				return deleted, err
			}
			if err := sleep(ctx, 10*time.Millisecond); err != nil {
				return deleted, err
			}
		}
	}
	return deleted, flush()
}

// Maintain converts what is left of library_item_tags, then prunes names an
// hour later and once a day, until ctx ends.
func Maintain(ctx context.Context, db *database.DB, log *slog.Logger) {
	for {
		start := time.Now()
		p, err := isPending(ctx, db)
		if err == nil && p {
			log.Info("library genres and actors: making them smaller in the background")
			var n int64
			if n, err = Convert(ctx, db); err == nil {
				log.Info("library genres and actors are smaller now; compact the database to give the space back to the disk",
					"rows", n, "elapsed", time.Since(start).Round(time.Second))
			}
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		log.Error("library genres and actors: conversion failed, trying again in 5 minutes", "err", err)
		if sleep(ctx, 5*time.Minute) != nil {
			return
		}
	}
	for wait := time.Hour; sleep(ctx, wait) == nil; wait = 24 * time.Hour {
		n, err := Prune(ctx, db)
		switch {
		case err != nil && ctx.Err() == nil:
			log.Warn("library names: removing unused ones failed", "err", err)
		case n > 0:
			log.Debug("removed unused library names", "names", n)
		}
	}
}
