package imports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
)

// completedPct matches the live tracker's watched threshold (docs/metrics.md).
const completedPct = 90.0

// Commit writes the staged plays with the saved mapping. It runs in the
// background in batches; a cancel or failure removes every play it added,
// so an import is all or nothing.
func (s *Service) Commit(ctx context.Context, id int64, allowed func(int64) bool) error {
	imp, err := s.readyImport(ctx, id)
	if err != nil {
		return err
	}
	if imp.Summary.Staged == 0 {
		return stateErr("There is nothing to import.")
	}
	m := imp.Mapping
	if len(m.Servers) == 0 {
		return stateErr("Map the source servers first.")
	}
	var anyTarget bool
	for _, d := range m.Servers {
		if d.TargetServerID != nil {
			if !allowed(*d.TargetServerID) {
				return inputErr("You cannot import into server %d.", *d.TargetServerID)
			}
			anyTarget = true
		}
	}
	if !anyTarget {
		return stateErr("Every source server is set to skip; nothing would be imported.")
	}
	// Every source server must be decided, and every user unless a default applies.
	var undecidedServers int
	decided := map[string]bool{}
	for _, d := range m.Servers {
		decided[d.ServerKey] = true
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT server_key FROM import_rows WHERE import_id=?`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && !decided[k] {
			undecidedServers++
		}
	}
	rows.Close()
	if undecidedServers > 0 {
		return stateErr("Decide where each source server's plays go (%d left).", undecidedServers)
	}
	if n, err := s.undecidedUsers(ctx, id, m); err != nil {
		return err
	} else if n > 0 {
		return stateErr("Decide what to do with each source user (%d left), or choose a default for unmatched users.", n)
	}
	if err := s.transition(ctx, id, StatusCommitting, StatusReady); err != nil {
		return err
	}
	err = s.run(id, StatusCommitting, "rows", func(ctx context.Context, j *job) { s.commit(ctx, j, imp) })
	if err != nil {
		_ = s.setStatus(context.WithoutCancel(ctx), id, StatusReady, "")
	}
	return err
}

type commitState struct {
	imp      *Import
	servers  map[string]*int64
	users    map[[2]string]UserDecision
	created  map[[2]string]int64 // (server_key,user_key) → media user id
	names    map[int64]string    // media user id → name
	window   int64
	addr     func(string) string
	res      Result
	insert   *sql.Stmt
	exists   *sql.Stmt
	probable *sql.Stmt
	short    *sql.Stmt
}

func (s *Service) commit(ctx context.Context, j *job, imp *Import) {
	id := imp.ID
	j.total.Store(imp.Summary.Staged)
	cs := &commitState{imp: imp, servers: map[string]*int64{}, users: map[[2]string]UserDecision{},
		created: map[[2]string]int64{}, names: map[int64]string{}, window: int64(imp.Mapping.DuplicateWindowMinutes) * 60_000,
		addr: s.AddressFilter}
	for _, d := range imp.Mapping.Servers {
		cs.servers[d.ServerKey] = d.TargetServerID
	}
	for _, d := range imp.Mapping.Users {
		cs.users[[2]string{d.ServerKey, d.UserKey}] = d
	}

	err := s.commitRows(ctx, j, cs)
	if err != nil {
		if s.shutdown() && !j.userCancel.Load() {
			return // the next start removes the partial import
		}
		cctx, cancel := s.cleanupCtx()
		defer cancel()
		n, derr := s.deletePlays(cctx, id, nil)
		msg := fmt.Sprintf("Commit failed: %s. The %d plays it had added were removed; nothing was imported.", userMessage(err), n)
		if j.userCancel.Load() {
			msg = fmt.Sprintf("Commit cancelled. The %d plays it had added were removed; nothing was imported.", n)
		}
		if derr != nil {
			s.log.Error("undo import", "import_id", id, "err", derr)
			msg = "The commit stopped and removing its plays failed: " + userMessage(derr) + ". Use Roll back to remove them."
			_ = s.setStatus(cctx, id, StatusCommitted, msg)
			return
		}
		_ = s.setStatus(cctx, id, StatusReady, msg)
		return
	}

	sum := imp.Summary
	res := cs.res
	sum.Result = &res
	sb, _ := json.Marshal(sum)
	now := s.now().UnixMilli()
	wctx := context.WithoutCancel(ctx)
	if _, err := s.db.W.ExecContext(wctx, `UPDATE imports SET status=?, summary=?, message='', committed_at=?, updated_at=? WHERE id=?`,
		StatusCommitted, string(sb), now, now, id); err != nil {
		s.log.Error("save import result", "import_id", id, "err", err)
		return
	}
	if err := s.clearStaging(wctx, id); err != nil {
		s.log.Warn("clear import staging", "import_id", id, "err", err)
	}
	_ = os.Remove(s.filePath(id))
	s.log.Info("history import committed", "import_id", id, "imported", res.Imported, "duplicates", res.ExistingDuplicates+res.ProbableDuplicates)
}

func (s *Service) commitRows(ctx context.Context, j *job, cs *commitState) error {
	var after int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		type row struct {
			seq                                   int64
			serverKey, userKey, userID, data, key string
			userName, itemID, title               string
			started                               int64
		}
		rows, err := s.db.R.QueryContext(ctx, `SELECT seq,server_key,user_key,user_id,user_name,item_id,title,started_at,source_key,data
			FROM import_rows WHERE import_id=? AND seq>? ORDER BY seq LIMIT ?`, cs.imp.ID, after, batchSize)
		if err != nil {
			return err
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.seq, &r.serverKey, &r.userKey, &r.userID, &r.userName, &r.itemID, &r.title, &r.started, &r.key, &r.data); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		after = batch[len(batch)-1].seq
		err = s.db.Tx(ctx, func(tx *sql.Tx) error {
			if err := cs.prepare(ctx, tx); err != nil {
				return err
			}
			defer cs.close()
			for _, r := range batch {
				var h providers.HistoricalPlay
				if err := json.Unmarshal([]byte(r.data), &h); err != nil {
					return fmt.Errorf("staged row %d: %w", r.seq, err)
				}
				if err := cs.one(ctx, tx, r.serverKey, r.userKey, r.key, &h); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		j.done.Add(int64(len(batch)))
	}
}

func (cs *commitState) prepare(ctx context.Context, tx *sql.Tx) error {
	var err error
	if cs.insert, err = tx.PrepareContext(ctx, insertPlaySQL); err != nil {
		return err
	}
	if cs.exists, err = tx.PrepareContext(ctx, `SELECT EXISTS(SELECT 1 FROM plays WHERE server_id=? AND import_key=?)`); err != nil {
		return err
	}
	if cs.short, err = tx.PrepareContext(ctx, shortplays.MarkSQL); err != nil {
		return err
	}
	// Same predicate as the preview, over a one-row "r".
	cs.probable, err = tx.PrepareContext(ctx, `SELECT `+probableDupSQL+` FROM (SELECT ?4 AS started_at, ?5 AS item_id, ?6 AS title, ?7 AS user_key, ?8 AS user_name, ?9 AS user_id, ?10 AS source) r`)
	return err
}

func (cs *commitState) close() {
	for _, st := range []*sql.Stmt{cs.insert, cs.exists, cs.probable, cs.short} {
		if st != nil {
			st.Close()
		}
	}
}

// one decides and inserts a single staged play.
func (cs *commitState) one(ctx context.Context, tx *sql.Tx, serverKey, uKey, key string, h *providers.HistoricalPlay) error {
	target := cs.servers[serverKey]
	if target == nil {
		cs.res.SkippedServers++
		return nil
	}
	d, ok := cs.users[[2]string{serverKey, uKey}]
	if !ok {
		d = UserDecision{Action: cs.imp.Mapping.DefaultUserAction}
	}
	var mediaUserID any
	userName := h.UserName
	switch d.Action {
	case ActionSkip:
		cs.res.SkippedUsers++
		return nil
	case ActionMap:
		mediaUserID = *d.MediaUserID
		if userName == "" {
			name, err := cs.mediaUserName(ctx, tx, *d.MediaUserID)
			if err != nil {
				return err
			}
			userName = name
		}
	case ActionCreate:
		uid, err := cs.createUser(ctx, tx, *target, serverKey, uKey, h)
		if err != nil {
			return err
		}
		mediaUserID = uid
	case ActionUnlinked:
	default:
		return fmt.Errorf("no decision for user %q", uKey)
	}

	var dup bool
	if err := cs.exists.QueryRowContext(ctx, *target, key).Scan(&dup); err != nil {
		return err
	}
	if dup {
		cs.res.ExistingDuplicates++
		return nil
	}
	if cs.imp.Mapping.SkipProbableDuplicates {
		if err := cs.probable.QueryRowContext(ctx, *target, cs.window, cs.imp.ID,
			h.StartedAt.UnixMilli(), h.Item.ID, h.Item.Title, uKey, h.UserName, h.UserID, h.Source).Scan(&dup); err != nil {
			return err
		}
		if dup {
			cs.res.ProbableDuplicates++
			return nil
		}
	}
	args := cs.playArgs(*target, mediaUserID, userName, key, h)
	res, err := cs.insert.ExecContext(ctx, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		cs.res.ExistingDuplicates++
		return nil
	}
	playID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := cs.short.ExecContext(ctx, playID); err != nil {
		return err
	}
	cs.res.Imported++
	if mediaUserID != nil {
		_, err := tx.ExecContext(ctx, `UPDATE media_users SET last_activity_at=MAX(COALESCE(last_activity_at,0),?) WHERE id=?`, h.StartedAt.UnixMilli(), mediaUserID)
		return err
	}
	return nil
}

func (cs *commitState) mediaUserName(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	if n, ok := cs.names[id]; ok {
		return n, nil
	}
	var name string
	err := tx.QueryRowContext(ctx, `SELECT name FROM media_users WHERE id=?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("a mapped media user was deleted; review the user mapping")
	}
	cs.names[id] = name
	return name, err
}

// createUser adds the source user to the target server's media users (or
// finds them, if inventory sync has added them meanwhile).
func (cs *commitState) createUser(ctx context.Context, tx *sql.Tx, serverID int64, serverKey, uKey string, h *providers.HistoricalPlay) (int64, error) {
	k := [2]string{serverKey, uKey}
	if id, ok := cs.created[k]; ok {
		return id, nil
	}
	if h.UserID == "" {
		return 0, fmt.Errorf("user %q has no id to add", uKey)
	}
	now := h.StartedAt.UnixMilli()
	var id int64
	var inserted bool
	err := tx.QueryRowContext(ctx, `INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(server_id,remote_id) DO UPDATE SET name=CASE WHEN media_users.name='' THEN excluded.name ELSE media_users.name END
		RETURNING id, first_seen_at=?`, serverID, h.UserID, h.UserName, now, now, now).Scan(&id, &inserted)
	if err != nil {
		return 0, err
	}
	if inserted {
		cs.res.UsersCreated++
	}
	cs.created[k] = id
	return id, nil
}

// importedProfile is the profile name to store for a play. Silo's history
// gives the profile's UUID when it has no name.
func importedProfile(name string) string {
	if uuidRE.MatchString(name) {
		return ""
	}
	return clean(name, 100)
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

const insertPlaySQL = `INSERT INTO plays(
	server_id,remote_session_id,media_user_id,user_name,profile_name,
	item_remote_id,item_type,title,series_title,season_number,episode_number,year,library_remote_id,
	client,device_name,app_version,ip_address,
	started_at,stopped_at,last_seen_at,media_duration_ms,
	last_position_ms,max_position_ms,watched_ms,paused_ms,
	play_method,video_decision,audio_decision,transcode_reasons,hw_accel,container,
	source_video_codec,source_audio_codec,source_width,source_height,source_bitrate,source_hdr,
	stream_video_codec,stream_audio_codec,stream_width,stream_height,stream_bitrate,
	subtitle_codec,state,outcome,end_reason,completion_pct,source,provenance,import_key,import_id)
	VALUES(?,'',?,?,?, ?,?,?,?,?,?,?,?, ?,?,?,?, ?,?,?,?, ?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?, ?,'ended',?,'imported',?,?,?,?,?)
	ON CONFLICT(server_id,import_key) DO NOTHING`

func nullPositive(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

func nullIntPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// playArgs maps a play to insertPlaySQL. Unknown values stay NULL or empty;
// nothing is estimated (est_bytes stays NULL).
func (cs *commitState) playArgs(serverID int64, mediaUserID any, userName, key string, h *providers.HistoricalPlay) []any {
	src := providers.StreamInfo{}
	if h.SourceMedia != nil {
		src = *h.SourceMedia
	}
	out := providers.StreamInfo{}
	if h.Output != nil {
		out = *h.Output
	}
	ti := providers.TranscodeInfo{}
	if h.Transcode != nil {
		ti = *h.Transcode
	}
	reasons := "[]"
	if len(ti.Reasons) > 0 {
		b, _ := json.Marshal(ti.Reasons)
		reasons = string(b)
	}
	container := src.Container
	if out.Container != "" {
		container = out.Container
	}
	addr := ""
	if cs.imp.Mapping.IncludeAddresses {
		addr = clean(h.RemoteAddress, 64)
		if cs.addr != nil {
			addr = cs.addr(addr)
		}
	}
	var stopped any
	lastSeen := h.StartedAt.UnixMilli() + h.WatchedMS
	if !h.StoppedAt.IsZero() {
		stopped = h.StoppedAt.UnixMilli()
		lastSeen = h.StoppedAt.UnixMilli()
	}
	var endPos, paused int64
	if h.EndPositionMS != nil {
		endPos = *h.EndPositionMS
	}
	if h.PausedMS != nil {
		paused = *h.PausedMS
	}
	pct, outcome := completion(h)

	prov := map[string]any{
		"imported":    true,
		"import_id":   cs.imp.ID,
		"source_kind": string(cs.imp.Kind),
		"source":      h.Source,
		"import_key":  key,
	}
	if h.SourceID != "" {
		prov["original_id"] = h.SourceID
	}
	if cs.imp.FileName != "" {
		prov["file_name"] = cs.imp.FileName
	}
	if h.UserID != "" {
		prov["original_user_id"] = h.UserID
	}
	if h.ServerKey != "" && !strings.HasPrefix(h.ServerKey, "server:") {
		prov["original_server"] = h.ServerKey
	}
	var unknown []string
	if h.StartApprox {
		prov["start_approximate"] = true
	}
	if h.StopDerived {
		prov["stop_derived"] = true
	}
	if h.WatchedApprox {
		prov["watched_approximate"] = true
	}
	if h.StoppedAt.IsZero() {
		unknown = append(unknown, "stopped_at")
	}
	if h.PausedMS == nil {
		unknown = append(unknown, "paused")
	}
	if h.EndPositionMS == nil {
		unknown = append(unknown, "position")
	}
	if h.Method == providers.MethodUnknown {
		unknown = append(unknown, "play_method")
	}
	if h.SourceMedia == nil && h.Output == nil {
		unknown = append(unknown, "stream_details")
	}
	if len(unknown) > 0 {
		prov["not_recorded"] = unknown
	}
	if len(h.Extra) > 0 {
		prov["extra"] = h.Extra
	}
	pb, _ := json.Marshal(prov)

	return []any{
		serverID, mediaUserID, userName, importedProfile(h.Extra["profile"]),
		clean(h.Item.ID, 200), string(h.Item.Type), h.Item.Title, h.Item.SeriesTitle, nullIntPtr(h.Item.SeasonNumber), nullIntPtr(h.Item.EpisodeNumber), nullIntPtr(h.Item.Year), clean(h.Item.LibraryID, 200),
		h.Client, h.DeviceName, clean(h.ClientVersion, 100), addr,
		h.StartedAt.UnixMilli(), stopped, lastSeen, nullPositive(h.Item.DurationMS),
		endPos, endPos, h.WatchedMS, paused,
		string(h.Method), clean(ti.VideoDecision, 20), clean(ti.AudioDecision, 20), reasons, clean(ti.HWAccel, 50), clean(container, 50),
		clean(src.VideoCodec, 50), clean(src.AudioCodec, 50), nullPositive(int64(src.Width)), nullPositive(int64(src.Height)), nullPositive(src.Bitrate), clean(src.HDR, 30),
		clean(out.VideoCodec, 50), clean(out.AudioCodec, 50), nullPositive(int64(out.Width)), nullPositive(int64(out.Height)), nullPositive(out.Bitrate),
		clean(src.SubtitleCodec, 50), outcome, pct, "import:" + h.Source, string(pb), key, cs.imp.ID,
	}
}

// completion derives the completion percentage and outcome from what the
// source recorded, using the live tracker's rules (docs/metrics.md).
func completion(h *providers.HistoricalPlay) (any, any) {
	var pct *float64
	switch {
	case h.CompletionPct != nil:
		v := *h.CompletionPct
		pct = &v
	case h.Item.DurationMS > 0 && h.EndPositionMS != nil:
		v := math.Min(100, float64(*h.EndPositionMS)/float64(h.Item.DurationMS)*100)
		pct = &v
	}
	var outcome string
	switch {
	case h.Outcome != "":
		outcome = h.Outcome
	case h.Completed != nil && *h.Completed:
		outcome = "completed"
	case pct != nil && *pct >= completedPct:
		outcome = "completed"
	case h.Completed != nil || pct != nil:
		outcome = "abandoned"
	default:
		outcome = "unknown"
	}
	var p any
	if pct != nil {
		p = math.Round(*pct*10) / 10
	}
	return p, outcome
}

// Rollback deletes every play an import created. The import record stays,
// marked rolled back, for the audit trail.
func (s *Service) Rollback(ctx context.Context, id int64, allowed func(int64) bool) error {
	imp, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if imp.Status != StatusCommitted {
		return stateErr("Only committed imports can be rolled back.")
	}
	targets, err := s.targetsOf(ctx, id)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if !allowed(t) {
			return inputErr("This import wrote to a server outside your access; ask an administrator with access to every server.")
		}
	}
	if err := s.transition(ctx, id, StatusRollingBack, StatusCommitted); err != nil {
		return err
	}
	err = s.run(id, StatusRollingBack, "rows", func(ctx context.Context, j *job) {
		var total int64
		_ = s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM plays WHERE import_id=?`, id).Scan(&total)
		j.total.Store(total)
		n, err := s.deletePlays(ctx, id, &j.done)
		wctx := context.WithoutCancel(ctx)
		if err != nil {
			if !s.shutdown() {
				_ = s.setStatus(wctx, id, StatusCommitted, fmt.Sprintf("Rollback stopped after removing %d plays: %s. Run it again.", n, userMessage(err)))
			}
			return
		}
		sum := imp.Summary
		if sum.Result == nil {
			sum.Result = &Result{}
		}
		sum.Result.RolledBack += n
		sb, _ := json.Marshal(sum)
		now := s.now().UnixMilli()
		_, _ = s.db.W.ExecContext(wctx, `UPDATE imports SET status=?, summary=?, message='', rolled_back_at=?, updated_at=? WHERE id=?`,
			StatusRolledBack, string(sb), now, now, id)
		s.log.Info("history import rolled back", "import_id", id, "removed", n)
	})
	if err != nil {
		_ = s.setStatus(context.WithoutCancel(ctx), id, StatusCommitted, "")
	}
	return err
}
