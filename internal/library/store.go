package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/itemtags"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// SyncState is a server's library sync state.
type SyncState struct {
	ServerID       int64  `json:"server_id"`
	Enabled        bool   `json:"enabled"`
	Generation     int64  `json:"generation"`
	Running        bool   `json:"running"` // a pass is in progress (possibly paused after an error or a restart)
	PassStartedAt  *int64 `json:"pass_started_at"`
	LastCompleteAt *int64 `json:"last_complete_at"`
	LastAttemptAt  *int64 `json:"last_attempt_at"`
	CompletePasses int64  `json:"complete_passes"`
	BaselineAt     *int64 `json:"baseline_at"`
	ItemsSeen      int64  `json:"items_seen"`
	ItemsTotal     *int64 `json:"items_total"`
	LastError      string `json:"last_error"`
	LastAdded      int64  `json:"last_added"`
	LastRemoved    int64  `json:"last_removed"`
	// LastIncrementalAt is the start of the last finished quick (incremental)
	// pass; a complete pass counts as one.
	LastIncrementalAt *int64 `json:"last_incremental_at"`
	// Incremental is true when this server's adapter can list only the items
	// changed since a time (filled by Status, not stored).
	Incremental bool `json:"incremental"`

	incrRunning   bool
	incrStartedAt *int64
	incrSince     *int64
	incrFailedAt  *int64
}

// state returns a server's sync state; a server never synced gets defaults.
func (s *Service) state(ctx context.Context, serverID int64) (*SyncState, error) {
	return loadState(ctx, s.db.R, serverID)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func loadState(ctx context.Context, q queryer, serverID int64) (*SyncState, error) {
	st := &SyncState{ServerID: serverID, Enabled: true}
	err := q.QueryRowContext(ctx, `SELECT enabled,generation,running,pass_started_at,last_complete_at,last_attempt_at,complete_passes,
		baseline_at,items_seen,items_total,last_error,last_added,last_removed,last_incremental_at,incr_running,incr_started_at,incr_since,
		incr_failed_at FROM library_sync WHERE server_id=?`, serverID).
		Scan(&st.Enabled, &st.Generation, &st.Running, &st.PassStartedAt, &st.LastCompleteAt, &st.LastAttemptAt, &st.CompletePasses,
			&st.BaselineAt, &st.ItemsSeen, &st.ItemsTotal, &st.LastError, &st.LastAdded, &st.LastRemoved,
			&st.LastIncrementalAt, &st.incrRunning, &st.incrStartedAt, &st.incrSince, &st.incrFailedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	return st, err
}

// SetEnabled turns the sync of one server on or off. Turning it off keeps
// the tracked items; a pass in progress stops at the next page.
func (s *Service) SetEnabled(ctx context.Context, serverID int64, enabled bool) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO library_sync(server_id,enabled) VALUES(?,?)
		ON CONFLICT(server_id) DO UPDATE SET enabled=excluded.enabled`, serverID, enabled)
	return err
}

// fail records a failed (or paused) pass. The pass keeps its position.
func (s *Service) fail(ctx context.Context, serverID int64, msg string) error {
	now := s.now().UnixMilli()
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO library_sync(server_id,last_error,last_attempt_at) VALUES(?,?,?)
		ON CONFLICT(server_id) DO UPDATE SET last_error=excluded.last_error, last_attempt_at=excluded.last_attempt_at`, serverID, msg, now)
	if err != nil {
		return err
	}
	return errors.New(msg)
}

type passLibrary struct {
	ID, Name string
	Cursor   string
	Done     bool
}

// beginPass starts a new pass over libs.
func (s *Service) beginPass(ctx context.Context, serverID int64, libs []providers.Library) (*SyncState, error) {
	now := s.now().UnixMilli()
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_sync(server_id,generation,running,pass_started_at,last_attempt_at,items_seen,items_total,last_error)
			VALUES(?,1,1,?,?,0,NULL,'')
			ON CONFLICT(server_id) DO UPDATE SET generation=generation+1, running=1, pass_started_at=excluded.pass_started_at,
				last_attempt_at=excluded.last_attempt_at, items_seen=0, items_total=NULL, last_error=''`, serverID, now, now); err != nil {
			return err
		}
		var gen int64
		if err := tx.QueryRowContext(ctx, `SELECT generation FROM library_sync WHERE server_id=?`, serverID).Scan(&gen); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM library_sync_libraries WHERE server_id=?`, serverID); err != nil {
			return err
		}
		for i, l := range libs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO library_sync_libraries(server_id,library_remote_id,name,position,generation)
				VALUES(?,?,?,?,?)`, serverID, l.ID, l.Name, i, gen); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.state(ctx, serverID)
}

func (s *Service) passLibraries(ctx context.Context, serverID, gen int64) ([]passLibrary, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT library_remote_id,name,cursor,done FROM library_sync_libraries
		WHERE server_id=? AND generation=? ORDER BY position`, serverID, gen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []passLibrary
	for rows.Next() {
		var l passLibrary
		if err := rows.Scan(&l.ID, &l.Name, &l.Cursor, &l.Done); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// resolution derives a display class from the video dimensions, with the
// same thresholds the playback analytics use for source resolution.
func resolution(w, h int) string {
	return analytics.ResolutionLabel(sql.NullInt64{Int64: int64(w), Valid: w > 0}, sql.NullInt64{Int64: int64(h), Valid: h > 0})
}

// metaHash fingerprints everything stored about an item except timestamps,
// so unchanged items are not rewritten on every pass.
func metaHash(libraryID string, it *providers.LibraryItem) string {
	b, _ := json.Marshal(struct {
		L string
		I *providers.LibraryItem
	}{libraryID, it})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func nullIntPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullPos(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

// savePage stores one page of items and the pass position in one
// transaction, so a restart never loses or repeats a page's bookkeeping.
func (s *Service) savePage(ctx context.Context, serverID int64, st *SyncState, lib passLibrary, items []providers.LibraryItem, next string, done bool, total *int64) error {
	now := s.now().UnixMilli()
	baseline := st.BaselineAt != nil
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		seen, err := upsertItems(ctx, tx, serverID, st.Generation, lib, items, now, baseline)
		if err != nil {
			return err
		}
		// A server may repeat the total on every page (Jellyfin 10.11 does),
		// so the server's total moves by the change in this library's total
		// rather than adding the reported total again.
		var delta *int64
		if total != nil {
			var prev sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT items_total FROM library_sync_libraries WHERE server_id=? AND library_remote_id=?`,
				serverID, lib.ID).Scan(&prev); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			d := *total - prev.Int64
			delta = &d
		}
		if _, err := tx.ExecContext(ctx, `UPDATE library_sync_libraries SET cursor=?, done=?, items_seen=items_seen+?,
			items_total=COALESCE(?,items_total) WHERE server_id=? AND library_remote_id=?`,
			next, done, seen, total, serverID, lib.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE library_sync SET items_seen=items_seen+?, items_total=CASE WHEN ? IS NULL THEN items_total
			ELSE COALESCE(items_total,0)+? END, last_attempt_at=?, last_error='' WHERE server_id=?`, seen, delta, delta, now, serverID)
		return err
	})
}

// pageTx prepares each statement once per page. Compiling the ones that write
// an item, with the item triggers, takes longer than running them.
type pageTx struct {
	tx    *sql.Tx // closes the statements when it ends
	stmts map[string]*sql.Stmt
}

func (p *pageTx) prepare(ctx context.Context, q string) (*sql.Stmt, error) {
	if st := p.stmts[q]; st != nil {
		return st, nil
	}
	st, err := p.tx.PrepareContext(ctx, q)
	if err == nil {
		p.stmts[q] = st
	}
	return st, err
}

func (p *pageTx) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	st, err := p.prepare(ctx, q)
	if err != nil {
		return nil, err
	}
	return st.ExecContext(ctx, args...)
}

func (p *pageTx) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	st, err := p.prepare(ctx, q)
	if err != nil {
		return p.tx.QueryRowContext(ctx, q, args...) // returns the error in the row
	}
	return st.QueryRowContext(ctx, args...)
}

// upsertItems stores the valid items of a page and returns how many it stored.
func upsertItems(ctx context.Context, tx *sql.Tx, serverID, gen int64, lib passLibrary, items []providers.LibraryItem, now int64, baseline bool) (int64, error) {
	var seen int64
	page := &pageTx{tx: tx, stmts: map[string]*sql.Stmt{}}
	for i := range items {
		it := &items[i]
		if it.ID == "" || len(it.ID) > 200 {
			continue
		}
		libID := lib.ID
		if libID == "" {
			libID = it.LibraryID
		}
		if err := upsertItem(ctx, page, serverID, gen, libID, it, now, baseline); err != nil {
			return seen, err
		}
		seen++
	}
	return seen, nil
}

func upsertItem(ctx context.Context, tx *pageTx, serverID, gen int64, libID string, it *providers.LibraryItem, now int64, baseline bool) error {
	hash := metaHash(libID, it)
	var (
		id        int64
		oldHash   string
		removedAt *int64
	)
	err := tx.QueryRowContext(ctx, `SELECT id,meta_hash,removed_at FROM library_items WHERE server_id=? AND remote_id=?`, serverID, it.ID).
		Scan(&id, &oldHash, &removedAt)
	isNew := errors.Is(err, sql.ErrNoRows)
	if err != nil && !isNew {
		return err
	}
	var added any
	if !it.AddedAt.IsZero() {
		added = it.AddedAt.UnixMilli()
	}
	var size any
	if it.SizeBytes != nil && *it.SizeBytes > 0 {
		size = *it.SizeBytes
	}
	cut := func(v string, n int) string {
		v = strings.TrimSpace(v)
		if len(v) > n {
			return v[:n]
		}
		return v
	}
	meta := []any{libID, string(it.Type), cut(it.Title, 500), cut(it.ParentID, 200), cut(it.ParentTitle, 500),
		nullIntPtr(it.SeasonNumber), nullIntPtr(it.EpisodeNumber), nullIntPtr(it.Year), added, nullPos(it.RuntimeMS),
		cut(strings.ToLower(it.Container), 40), cut(strings.ToLower(it.VideoCodec), 40), nullPos(int64(it.Width)), nullPos(int64(it.Height)),
		resolution(it.Width, it.Height), cut(it.HDR, 40), cut(strings.Join(it.AudioCodecs, ","), 200), nullPos(it.Bitrate), size,
		cut(it.ProviderIDs.IMDb, 64), cut(it.ProviderIDs.TMDb, 64), cut(it.ProviderIDs.TVDb, 64), hash}
	switch {
	case isNew:
		args := append([]any{serverID, it.ID}, meta...)
		args = append(args, now, now, gen)
		if err := tx.QueryRowContext(ctx, `INSERT INTO library_items(server_id,remote_id,library_remote_id,item_type,title,parent_remote_id,parent_title,
			season_number,episode_number,year,added_at,runtime_ms,container,video_codec,width,height,resolution,hdr,audio_codecs,bitrate,size_bytes,
			imdb_id,tmdb_id,tvdb_id,meta_hash,first_seen_at,last_seen_at,seen_gen) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			RETURNING id`, args...).Scan(&id); err != nil {
			return err
		}
	case oldHash != hash:
		args := append(meta, now, gen, id)
		if _, err := tx.ExecContext(ctx, `UPDATE library_items SET library_remote_id=?,item_type=?,title=?,parent_remote_id=?,parent_title=?,
			season_number=?,episode_number=?,year=?,added_at=?,runtime_ms=?,container=?,video_codec=?,width=?,height=?,resolution=?,hdr=?,
			audio_codecs=?,bitrate=?,size_bytes=?,imdb_id=?,tmdb_id=?,tvdb_id=?,meta_hash=?,last_seen_at=?,seen_gen=?,missing_syncs=0,removed_at=NULL
			WHERE id=?`, args...); err != nil {
			return err
		}
	case removedAt == nil:
		// The usual case in every complete pass. Not touching removed_at keeps
		// SQLite from rewriting the item's entry in every partial index.
		if _, err := tx.ExecContext(ctx, `UPDATE library_items SET last_seen_at=?, seen_gen=?, missing_syncs=0 WHERE id=?`, now, gen, id); err != nil {
			return err
		}
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE library_items SET last_seen_at=?, seen_gen=?, missing_syncs=0, removed_at=NULL WHERE id=?`, now, gen, id); err != nil {
			return err
		}
	}
	if isNew || oldHash != hash {
		genres, actors := make([]string, len(it.Genres)), make([]string, min(len(it.Actors), 20))
		for i := range genres {
			genres[i] = cut(it.Genres[i], 100)
		}
		for i := range actors {
			actors[i] = cut(it.Actors[i], 200)
		}
		if err := itemtags.Set(ctx, tx, id, isNew, genres, actors); err != nil {
			return err
		}
	}
	if !baseline {
		return nil
	}
	kind := ""
	switch {
	case isNew:
		kind = "added"
	case removedAt != nil:
		kind = "restored"
	}
	if kind == "" {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO library_item_events(server_id,item_id,ts,kind,library_remote_id,item_type,title,parent_title,
		season_number,episode_number,year) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, serverID, id, now, kind, libID, string(it.Type),
		cut(it.Title, 500), cut(it.ParentTitle, 500), nullIntPtr(it.SeasonNumber), nullIntPtr(it.EpisodeNumber), nullIntPtr(it.Year))
	return err
}

// removalBatch bounds each removal UPDATE so the writer is never held long.
const removalBatch = 5000

// finishPass completes a pass: items not listed by it are counted as
// missing, items missing from two complete passes in a row are marked
// removed, and the additions of the pass are returned as a digest.
func (s *Service) finishPass(ctx context.Context, serverID int64, st *SyncState) (*AddedDigest, error) {
	now := s.now().UnixMilli()
	baseline := st.BaselineAt != nil
	// Count items this pass did not list as missing, in id ranges so the
	// writer is held only briefly.
	for lastID := int64(0); ; {
		var hi int64
		var n int
		err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0), COUNT(*) FROM (SELECT id FROM library_items
			WHERE server_id=? AND removed_at IS NULL AND seen_gen<? AND id>? ORDER BY id LIMIT ?)`,
			serverID, st.Generation, lastID, removalBatch).Scan(&hi, &n)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		if _, err := s.db.W.ExecContext(ctx, `UPDATE library_items SET missing_syncs=missing_syncs+1
			WHERE server_id=? AND removed_at IS NULL AND seen_gen<? AND id>? AND id<=?`, serverID, st.Generation, lastID, hi); err != nil {
			return nil, err
		}
		lastID = hi
		if n < removalBatch {
			break
		}
	}
	var removed int64
	for {
		var n int64
		err := s.db.Tx(ctx, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, `SELECT id FROM library_items WHERE server_id=? AND removed_at IS NULL AND missing_syncs>=2 LIMIT ?`,
				serverID, removalBatch)
			if err != nil {
				return err
			}
			var ids []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, id)
			}
			rows.Close()
			for _, id := range ids {
				if baseline {
					if _, err := tx.ExecContext(ctx, `INSERT INTO library_item_events(server_id,item_id,ts,kind,library_remote_id,item_type,title,
						parent_title,season_number,episode_number,year) SELECT server_id,id,?,'removed',library_remote_id,item_type,title,parent_title,
						season_number,episode_number,year FROM library_items WHERE id=?`, now, id); err != nil {
						return err
					}
				}
				if _, err := tx.ExecContext(ctx, `UPDATE library_items SET removed_at=? WHERE id=?`, now, id); err != nil {
					return err
				}
			}
			n = int64(len(ids))
			return nil
		})
		if err != nil {
			return nil, err
		}
		removed += n
		if n < removalBatch {
			break
		}
	}
	digest := &AddedDigest{ServerID: serverID, Generation: st.Generation, Items: []AddedItem{}}
	if baseline && st.PassStartedAt != nil {
		if err := s.fillDigest(ctx, digest, serverID, *st.PassStartedAt); err != nil {
			return nil, err
		}
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE library_sync SET running=0, last_complete_at=?, complete_passes=complete_passes+1,
		baseline_at=COALESCE(baseline_at,?), last_error='', last_added=?, last_removed=?,
		last_incremental_at=COALESCE(pass_started_at,?), incr_running=0, incr_started_at=NULL, incr_since=NULL, incr_failed_at=NULL WHERE server_id=?`,
		now, now, digest.Count, removed, now, serverID); err != nil {
		return nil, err
	}
	if _, err := s.db.W.ExecContext(ctx, `DELETE FROM library_sync_incremental WHERE server_id=?`, serverID); err != nil {
		return nil, err
	}
	return digest, nil
}

// beginIncremental starts a quick pass over libs that reads items changed
// since `since`. It never touches the generation or the complete pass fields.
func (s *Service) beginIncremental(ctx context.Context, serverID int64, libs []providers.Library, since time.Time) (*SyncState, error) {
	now := s.now().UnixMilli()
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE library_sync SET incr_running=1, incr_started_at=?, incr_since=?, incr_failed_at=NULL WHERE server_id=?`,
			now, since.UnixMilli(), serverID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM library_sync_incremental WHERE server_id=?`, serverID); err != nil {
			return err
		}
		for i, l := range libs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO library_sync_incremental(server_id,library_remote_id,name,position)
				VALUES(?,?,?,?)`, serverID, l.ID, l.Name, i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.state(ctx, serverID)
}

func (s *Service) incrementalLibraries(ctx context.Context, serverID int64) ([]passLibrary, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT library_remote_id,name,cursor,done FROM library_sync_incremental
		WHERE server_id=? ORDER BY position`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []passLibrary
	for rows.Next() {
		var l passLibrary
		if err := rows.Scan(&l.ID, &l.Name, &l.Cursor, &l.Done); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// saveIncrementalPage stores one page of a quick pass and its position. The
// items are upserted under the current generation, which marks them as seen
// but leaves every removal counter of other items alone.
func (s *Service) saveIncrementalPage(ctx context.Context, serverID int64, st *SyncState, lib passLibrary, items []providers.LibraryItem, next string, done bool) error {
	now := s.now().UnixMilli()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := upsertItems(ctx, tx, serverID, st.Generation, lib, items, now, st.BaselineAt != nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE library_sync_incremental SET cursor=?, done=? WHERE server_id=? AND library_remote_id=?`,
			next, done, serverID, lib.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE library_sync SET last_error='' WHERE server_id=?`, serverID)
		return err
	})
}

// finishIncremental completes a quick pass and returns its additions.
func (s *Service) finishIncremental(ctx context.Context, serverID int64, st *SyncState) (*AddedDigest, error) {
	started := s.now().UnixMilli()
	if st.incrStartedAt != nil {
		started = *st.incrStartedAt
	}
	// Generations are small counters; a quick pass is identified by its start
	// time so every digest has its own notification key.
	digest := &AddedDigest{ServerID: serverID, Generation: started, Incremental: true, Items: []AddedItem{}}
	if err := s.fillDigest(ctx, digest, serverID, started); err != nil {
		return nil, err
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE library_sync SET incr_running=0, last_incremental_at=?, incr_failed_at=NULL WHERE server_id=?`,
		started, serverID); err != nil {
		return nil, err
	}
	if _, err := s.db.W.ExecContext(ctx, `DELETE FROM library_sync_incremental WHERE server_id=?`, serverID); err != nil {
		return nil, err
	}
	return digest, nil
}

// failIncremental notes a failed quick pass; it retries later and the
// complete pass state is left alone.
func (s *Service) failIncremental(ctx context.Context, serverID int64) {
	_, _ = s.db.W.ExecContext(ctx, `UPDATE library_sync SET incr_failed_at=? WHERE server_id=?`, s.now().UnixMilli(), serverID)
}
