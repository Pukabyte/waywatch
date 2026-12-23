package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Library text search. Migration 0030 describes the index; IndexSearch keeps
// it up to date and searchIDs reads it.

const (
	// indexBatch is how many queued items one transaction indexes. That
	// holds the writer for about 15 ms, and up to 0.4 s now and then when
	// the index merges its segments (one million items).
	indexBatch = 2000
	// indexPause lets other writers in between two batches.
	indexPause = 20 * time.Millisecond
	// parentBatch is how many parent titles one transaction checks when
	// dropping those without items.
	parentBatch = 2000
)

// indexLoop indexes queued items at once (after an upgrade that is the whole
// library) and then on every tick, until ctx ends.
func (s *Service) indexLoop(ctx context.Context) {
	t := time.NewTicker(s.opts.Tick)
	defer t.Stop()
	for {
		start := time.Now()
		n, err := s.IndexSearch(ctx)
		switch {
		case err != nil && !errors.Is(err, context.Canceled):
			s.log.Error("library search index failed", "err", err)
		case n > 0:
			s.log.Debug("library search index updated", "items", n, "elapsed", time.Since(start))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// IndexSearch brings the search index up to date with the queued items, in
// batches, and returns how many it handled. Stopping it loses nothing: what
// is left stays queued, and searches stay exact meanwhile.
func (s *Service) IndexSearch(ctx context.Context) (int, error) {
	total, gone := 0, false
	for {
		n, g, err := s.indexOnce(ctx)
		total += n
		gone = gone || g
		if err != nil {
			return total, err
		}
		if n < indexBatch {
			break
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(indexPause):
		}
	}
	if gone {
		return total, s.dropUnusedParents(ctx)
	}
	return total, nil
}

// indexOnce indexes the first indexBatch queued items in one transaction.
// gone reports that some of them no longer exist.
func (s *Service) indexOnce(ctx context.Context) (n int, gone bool, err error) {
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(id), COUNT(*) FROM (SELECT id FROM library_search_queue ORDER BY id LIMIT ?)`,
			indexBatch).Scan(&last, &n); err != nil || n == 0 {
			return err
		}
		// CROSS JOIN keeps the queue as the outer loop; otherwise SQLite may
		// walk every item below the last queued id.
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library_search_queue q WHERE q.id<=?
			AND NOT EXISTS (SELECT 1 FROM library_items i WHERE i.id=q.id))`, last.Int64).Scan(&gone); err != nil {
			return err
		}
		for _, q := range []string{
			`INSERT INTO library_search(library_search,rowid,title) SELECT 'delete',q.id,q.indexed
				FROM library_search_queue q LEFT JOIN library_items i ON i.id=q.id
				WHERE q.id<=? AND q.indexed IS NOT NULL AND q.indexed IS NOT i.title`,
			`INSERT INTO library_search(rowid,title) SELECT i.id,i.title FROM library_search_queue q CROSS JOIN library_items i ON i.id=q.id
				WHERE q.id<=? AND q.indexed IS NOT i.title`,
			`INSERT OR IGNORE INTO library_search_parents(title) SELECT i.parent_title FROM library_search_queue q
				CROSS JOIN library_items i ON i.id=q.id
				WHERE q.id<=? AND i.parent_title<>'' AND i.removed_at IS NULL AND i.item_type<>'series'`,
			`DELETE FROM library_search_queue WHERE id<=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, last.Int64); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return n, gone, nil
}

// dropUnusedParents forgets the parent titles no present item has.
func (s *Service) dropUnusedParents(ctx context.Context) error {
	for after := ""; ; {
		var last sql.NullString
		if err := s.db.R.QueryRowContext(ctx, `SELECT MAX(title) FROM (SELECT title FROM library_search_parents WHERE title>? ORDER BY title LIMIT ?)`,
			after, parentBatch).Scan(&last); err != nil || !last.Valid {
			return err
		}
		if _, err := s.db.W.ExecContext(ctx, `DELETE FROM library_search_parents WHERE title>? AND title<=?
			AND NOT EXISTS (SELECT 1 FROM library_items i INDEXED BY library_items_by_title
				WHERE i.parent_title=library_search_parents.title COLLATE NOCASE AND i.removed_at IS NULL AND i.item_type<>'series')`,
			after, last.String); err != nil {
			return err
		}
		after = last.String
	}
}

// Reading an item by id costs far more than reading its titles from the
// index the scan uses, so the search index is only used when it leaves at
// most this share of the items, and never more than maxCandidates.
const (
	candidateShare = 25 // one in 25
	minCandidates  = 100
	maxCandidates  = 20_000
	// Pieces of the text (the first maxPieces) that at most rareItems titles
	// hold are enough to find the candidates. Asking for the others too would
	// read their whole lists, which takes long for common pieces.
	rareItems = 5_000
	maxPieces = 16
)

// The three sources of candidates: queued items, items by title, and items
// by parent title. The last argument is the most ids to return. CROSS JOIN
// and INDEXED BY because without statistics SQLite may walk the library
// instead.
const (
	queueCandidates  = `SELECT id FROM library_search_queue LIMIT ?`
	titleCandidates  = `SELECT rowid AS id FROM library_search WHERE library_search MATCH ? LIMIT ?`
	parentCandidates = `SELECT i.id FROM library_search_parents p CROSS JOIN library_items i INDEXED BY library_items_by_title
		ON i.parent_title=p.title COLLATE NOCASE WHERE p.title LIKE ? ESCAPE '\' AND i.removed_at IS NULL AND i.item_type<>'series' LIMIT ?`
	// idList reads the items of a JSON list of ids.
	idList = `json_each(?) c CROSS JOIN library_items i ON i.id=c.value`
)

// searchIDs returns the ids of the present, playable items that match where
// (which includes the LIKE condition for the text v). ok is false when a
// scan is the better or the only way: text too short for the index, a term
// that matches much of the library, or many items not indexed yet.
func (s *Service) searchIDs(ctx context.Context, v, like, where string, args []any) (ids []int64, ok bool, err error) {
	pieces := database.Trigrams(v)
	if len(pieces) == 0 {
		return nil, false, nil
	}
	// One snapshot, so an item cannot leave the queue between two reads.
	tx, err := s.db.R.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var items int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(items),0) FROM library_totals`).Scan(&items); err != nil {
		return nil, false, err
	}
	limit := min(max(items/candidateShare, minCandidates), maxCandidates)
	// After an upgrade the whole library is queued: find out without reading it.
	var backlog bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library_search_queue LIMIT 1 OFFSET ?)`, limit).Scan(&backlog); err != nil || backlog {
		return nil, false, err
	}
	// Listing titles costs the most, so give up on a common term sooner.
	titleLimit := limit * 3 / 4
	most := min(rareItems, titleLimit)
	var rare []string
	for _, p := range pieces[:min(len(pieces), maxPieces)] {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+titleCandidates+`)`, p, most+1).Scan(&n); err != nil {
			return nil, false, err
		}
		if n <= most {
			rare = append(rare, p)
		}
	}
	if len(rare) > 0 {
		pieces = rare
	}
	found := []int64{}
	for _, c := range []struct {
		q    string
		args []any
		max  int
	}{
		{queueCandidates, nil, limit},
		{parentCandidates, []any{like}, limit},
		{titleCandidates, []any{strings.Join(pieces, " AND ")}, titleLimit},
	} {
		n := min(limit-len(found), c.max)
		before := len(found)
		if found, err = appendIDs(ctx, tx, found, c.q, append(c.args, n+1)...); err != nil {
			return nil, false, err
		}
		if len(found)-before > n {
			return nil, false, nil
		}
	}
	slices.Sort(found)
	found = slices.Compact(found)
	ids, err = appendIDs(ctx, tx, []int64{}, `SELECT i.id FROM `+idList+` WHERE `+where, append([]any{jsonIDs(found)}, args...)...)
	return ids, err == nil, err
}

// appendIDs adds the ids q selects to ids. They come as one JSON list, which
// is many times faster than reading thousands of rows one by one.
func appendIDs(ctx context.Context, tx *sql.Tx, ids []int64, q string, args ...any) ([]int64, error) {
	var list string
	if err := tx.QueryRowContext(ctx, `SELECT json_group_array(id) FROM (`+q+`)`, args...).Scan(&list); err != nil {
		return nil, err
	}
	var more []int64
	if err := json.Unmarshal([]byte(list), &more); err != nil {
		return nil, err
	}
	return append(ids, more...), nil
}

func jsonIDs(ids []int64) string {
	b, _ := json.Marshal(ids) // a list of integers always encodes
	return string(b)
}
