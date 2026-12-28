package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Store persists Machine changes. Each observation's changes are written in a
// single transaction so a crash never leaves half-applied history.
type Store struct {
	db *database.DB
	// MinWatched: ended plays with less watched time than this (and not
	// completed) are discarded as noise, like Tautulli's ignore interval.
	// Zero keeps everything.
	MinWatched time.Duration
	// hub receives user.new and device.new events; set by NewTracker.
	hub *events.Hub
	// AfterUserSync, when set, runs after each successful account sync of a
	// server (automatic people linking).
	AfterUserSync func(ctx context.Context)
	// SyncEmails, when set, runs with each inventory sync and stores account
	// email addresses if an administrator turned that on.
	SyncEmails func(ctx context.Context, serverID int64, prov providers.Provider)
	// AddressFilter, when set, is applied to client IP addresses before they
	// are stored or shown live (privacy: truncate or drop). It must be
	// idempotent and safe for concurrent use.
	AddressFilter func(string) string
}

// NewUser is the payload of user.new events.
type NewUser struct {
	ServerID int64  `json:"server_id"`
	UserID   string `json:"user_id"` // the media server's id
	UserName string `json:"user_name"`
	Source   string `json:"source"` // inventory or playback
}

// NewDevice is the payload of device.new events.
type NewDevice struct {
	ServerID   int64  `json:"server_id"`
	DeviceID   string `json:"device_id"` // the media server's id
	DeviceName string `json:"device_name"`
	Client     string `json:"client"`
	AppVersion string `json:"app_version"`
	UserName   string `json:"user_name"`
}

// discoveries collects first sightings inside a transaction so they are only
// published after it commits.
type discoveries struct {
	users   []NewUser
	devices []NewDevice
}

func (s *Store) publish(serverID int64, d *discoveries) {
	if s.hub == nil || d == nil {
		return
	}
	for _, u := range d.users {
		s.hub.Publish(events.Event{Topic: events.TopicUserNew, ServerID: serverID, Data: u})
	}
	for _, dv := range d.devices {
		s.hub.Publish(events.Event{Topic: events.TopicDeviceNew, ServerID: serverID, Data: dv})
	}
}

// hasBaseline reports whether the server's first inventory sync completed.
// Before that, first sightings are not announced.
func hasBaseline(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, serverID int64) (bool, error) {
	var set bool
	err := q.QueryRowContext(ctx, `SELECT inventory_baseline_at IS NOT NULL FROM servers WHERE id=?`, serverID).Scan(&set)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return set, err
}

// NewStore creates a store.
func NewStore(db *database.DB) *Store { return &Store{db: db, MinWatched: 30 * time.Second} }

func ms(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func nullableInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullableBool(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

func positive(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

// Apply writes changes for one server.
func (s *Store) Apply(ctx context.Context, serverID int64, changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	found := &discoveries{}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		found = &discoveries{}
		q := &txStmts{ctx: ctx, tx: tx}
		for _, ch := range changes {
			p := ch.Play
			if s.AddressFilter != nil {
				p.RemoteAddress = s.AddressFilter(p.RemoteAddress)
			}
			userID, newUser, err := upsertUser(q, serverID, p)
			if err != nil {
				return err
			}
			p.MediaUserID, _ = userID.(int64)
			ch.Live.MediaUserID = p.MediaUserID
			deviceID, newDevice, err := upsertDevice(q, serverID, p, userID)
			if err != nil {
				return err
			}
			if newUser {
				found.users = append(found.users, NewUser{ServerID: serverID, UserID: p.UserID, UserName: p.UserName, Source: "playback"})
			}
			if newDevice {
				found.devices = append(found.devices, NewDevice{ServerID: serverID, DeviceID: p.DeviceID, DeviceName: p.DeviceName,
					Client: p.Client, AppVersion: p.ClientVersion, UserName: p.UserName})
			}
			switch ch.Kind {
			case ChangeStarted:
				id, err := insertPlay(q, serverID, p, userID, deviceID)
				if err != nil {
					return err
				}
				ch.Live.DBID = id
				p.DBID = id
			default:
				if p.DBID == 0 {
					// Defensive: an update for a play that was never stored.
					id, err := insertPlay(q, serverID, p, userID, deviceID)
					if err != nil {
						return err
					}
					ch.Live.DBID = id
					p.DBID = id
				}
				if ch.Kind == ChangeEnded && s.discard(p) {
					if err := q.exec(`DELETE FROM plays WHERE id=?`, p.DBID); err != nil {
						return err
					}
					continue
				}
				if err := updatePlay(q, p, userID, deviceID); err != nil {
					return err
				}
			}
			for _, e := range ch.Events {
				d := "{}"
				if e.Details != nil {
					b, _ := json.Marshal(e.Details)
					d = string(b)
				}
				if err := q.exec(`INSERT INTO play_events(play_id,ts,kind,position_ms,details) VALUES(?,?,?,?,?)`,
					p.DBID, e.At.UnixMilli(), string(e.Kind), e.PositionMS, d); err != nil {
					return err
				}
			}
		}
		if len(found.users)+len(found.devices) > 0 {
			ok, err := hasBaseline(ctx, tx, serverID)
			if err != nil {
				return err
			}
			if !ok {
				found = nil
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(serverID, found)
	return nil
}

func (s *Store) discard(p *Play) bool {
	if s.MinWatched <= 0 || p.Outcome == OutcomeCompleted {
		return false
	}
	return p.WatchedMS < s.MinWatched.Milliseconds() && p.StoppedAt.Sub(p.StartedAt) < s.MinWatched
}

// txStmts prepares each statement once per write transaction. A poll runs
// the same few statements for every active play, and preparing them again
// for each play cost more than executing them (see docs/performance.md).
// The statements are closed when the transaction ends.
type txStmts struct {
	ctx context.Context
	tx  *sql.Tx
	m   map[string]*sql.Stmt
}

func (q *txStmts) stmt(query string) (*sql.Stmt, error) {
	if st, ok := q.m[query]; ok {
		return st, nil
	}
	st, err := q.tx.PrepareContext(q.ctx, query)
	if err != nil {
		return nil, err
	}
	if q.m == nil {
		q.m = map[string]*sql.Stmt{}
	}
	q.m[query] = st
	return st, nil
}

func (q *txStmts) exec(query string, args ...any) error {
	st, err := q.stmt(query)
	if err != nil {
		return err
	}
	_, err = st.ExecContext(q.ctx, args...)
	return err
}

func (q *txStmts) queryRow(query string, args []any, dest ...any) error {
	st, err := q.stmt(query)
	if err != nil {
		return err
	}
	return st.QueryRowContext(q.ctx, args...).Scan(dest...)
}

// exists reports whether a (server_id, remote_id) row exists in table, which
// is one of the fixed names media_users or devices.
func exists(ctx context.Context, tx *sql.Tx, table string, serverID int64, remoteID string) (bool, error) {
	return (&txStmts{ctx: ctx, tx: tx}).exists(table, serverID, remoteID)
}

func (q *txStmts) exists(table string, serverID int64, remoteID string) (bool, error) {
	var one int
	err := q.queryRow(`SELECT 1 FROM `+table+` WHERE server_id=? AND remote_id=?`, []any{serverID, remoteID}, &one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// upsertUser stores the play's user and reports whether it was new.
func upsertUser(q *txStmts, serverID int64, p *Play) (any, bool, error) {
	if p.UserID == "" {
		return nil, false, nil
	}
	known, err := q.exists("media_users", serverID, p.UserID)
	if err != nil {
		return nil, false, err
	}
	now := p.LastSeenAt.UnixMilli()
	var id int64
	err = q.queryRow(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at,last_activity_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(server_id,remote_id) DO UPDATE SET
			name=CASE WHEN excluded.name<>'' THEN excluded.name ELSE media_users.name END,
			last_seen_at=MAX(media_users.last_seen_at, excluded.last_seen_at),
			last_activity_at=MAX(COALESCE(media_users.last_activity_at,0), excluded.last_activity_at)
		RETURNING id`, []any{serverID, p.UserID, p.UserName, now, now, now}, &id)
	return id, !known && err == nil, err
}

// upsertDevice stores the play's device and reports whether it was new.
func upsertDevice(q *txStmts, serverID int64, p *Play, userID any) (any, bool, error) {
	if p.DeviceID == "" {
		return nil, false, nil
	}
	known, err := q.exists("devices", serverID, p.DeviceID)
	if err != nil {
		return nil, false, err
	}
	now := p.LastSeenAt.UnixMilli()
	var id int64
	err = q.queryRow(`INSERT INTO devices(server_id,remote_id,name,client,app_version,last_user_id,first_seen_at,last_seen_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(server_id,remote_id) DO UPDATE SET
			name=excluded.name, client=excluded.client, app_version=excluded.app_version,
			last_user_id=COALESCE(excluded.last_user_id, devices.last_user_id),
			last_seen_at=MAX(devices.last_seen_at, excluded.last_seen_at)
		RETURNING id`, []any{serverID, p.DeviceID, p.DeviceName, p.Client, p.ClientVersion, userID, now, now}, &id)
	return id, !known && err == nil, err
}

func streamCols(p *Play) []any {
	reasons := "[]"
	var videoDec, audioDec, hw string
	if p.Transcode != nil {
		if len(p.Transcode.Reasons) > 0 {
			b, _ := json.Marshal(p.Transcode.Reasons)
			reasons = string(b)
		}
		videoDec, audioDec, hw = p.Transcode.VideoDecision, p.Transcode.AudioDecision, p.Transcode.HWAccel
	}
	out := providers.StreamInfo{}
	if p.Output != nil {
		out = *p.Output
	}
	container := p.Source.Container
	if out.Container != "" {
		container = out.Container
	}
	return []any{
		string(p.Method), videoDec, audioDec, reasons, hw, container,
		p.Source.VideoCodec, p.Source.AudioCodec, positive(int64(p.Source.Width)), positive(int64(p.Source.Height)), positive(p.Source.Bitrate), p.Source.HDR,
		out.VideoCodec, out.AudioCodec, positive(int64(out.Width)), positive(int64(out.Height)), positive(out.Bitrate),
		p.Source.SubtitleCodec, nullableBool(p.SubtitleBurnIn),
	}
}

func insertPlay(q *txStmts, serverID int64, p *Play, userID, deviceID any) (int64, error) {
	args := []any{serverID, p.SessionID, userID, deviceID, p.UserName, p.ProfileName,
		p.Item.ID, string(p.Item.Type), p.Item.Title, p.Item.SeriesTitle, nullableInt(p.Item.SeasonNumber), nullableInt(p.Item.EpisodeNumber), nullableInt(p.Item.Year), p.Item.LibraryID,
		p.Client, p.DeviceName, p.ClientVersion, p.RemoteAddress, nullableBool(p.IsRemote),
		p.StartedAt.UnixMilli(), ms(p.StoppedAt), p.LastSeenAt.UnixMilli(), positive(p.Item.DurationMS),
		p.StartPositionMS, p.LastPositionMS, p.MaxPositionMS, p.WatchedMS, p.PausedMS, p.PauseCount, p.SeekCount}
	args = append(args, streamCols(p)...)
	args = append(args, playStateCols(p)...)
	var id int64
	err := q.queryRow(`INSERT INTO plays(
		server_id,remote_session_id,media_user_id,device_id,user_name,profile_name,
		item_remote_id,item_type,title,series_title,season_number,episode_number,year,library_remote_id,
		client,device_name,app_version,ip_address,is_remote,
		started_at,stopped_at,last_seen_at,media_duration_ms,
		start_position_ms,last_position_ms,max_position_ms,watched_ms,paused_ms,pause_count,seek_count,
		play_method,video_decision,audio_decision,transcode_reasons,hw_accel,container,
		source_video_codec,source_audio_codec,source_width,source_height,source_bitrate,source_hdr,
		stream_video_codec,stream_audio_codec,stream_width,stream_height,stream_bitrate,
		subtitle_codec,subtitle_burn_in,
		est_bytes,state,outcome,end_reason,completion_pct,provenance)
		VALUES(?,?,?,?,?,?, ?,?,?,?,?,?,?,?, ?,?,?,?,?, ?,?,?,?, ?,?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?, ?,?, ?,?,?,?,?,?)
		RETURNING id`, args, &id)
	return id, err
}

func playStateCols(p *Play) []any {
	state := string(p.State)
	if p.Ended() {
		state = "ended"
	}
	var outcome any
	if p.Outcome != "" {
		outcome = string(p.Outcome)
	}
	var pct any
	if c := p.CompletionPct(); c != nil {
		pct = *c
	}
	var bytes any
	if b := p.EstimatedBytes(); b != nil {
		bytes = *b
	}
	prov := map[string]any{"estimated": p.Estimated}
	pb, _ := json.Marshal(prov)
	return []any{bytes, state, outcome, string(p.EndReason), pct, string(pb)}
}

func updatePlay(q *txStmts, p *Play, userID, deviceID any) error {
	args := []any{p.SessionID, userID, deviceID, p.UserName, p.ProfileName, p.Client, p.DeviceName, p.ClientVersion, p.RemoteAddress, nullableBool(p.IsRemote),
		ms(p.StoppedAt), p.LastSeenAt.UnixMilli(), positive(p.Item.DurationMS),
		p.LastPositionMS, p.MaxPositionMS, p.WatchedMS, p.PausedMS, p.PauseCount, p.SeekCount}
	args = append(args, streamCols(p)...)
	args = append(args, playStateCols(p)...)
	args = append(args, p.DBID)
	return q.exec(`UPDATE plays SET
		remote_session_id=?, media_user_id=?, device_id=?, user_name=?, profile_name=?, client=?, device_name=?, app_version=?, ip_address=?, is_remote=?,
		stopped_at=?, last_seen_at=?, media_duration_ms=?,
		last_position_ms=?, max_position_ms=?, watched_ms=?, paused_ms=?, pause_count=?, seek_count=?,
		play_method=?, video_decision=?, audio_decision=?, transcode_reasons=?, hw_accel=?, container=?,
		source_video_codec=?, source_audio_codec=?, source_width=?, source_height=?, source_bitrate=?, source_hdr=?,
		stream_video_codec=?, stream_audio_codec=?, stream_width=?, stream_height=?, stream_bitrate=?,
		subtitle_codec=?, subtitle_burn_in=?,
		est_bytes=?, state=?, outcome=?, end_reason=?, completion_pct=?, provenance=?
		WHERE id=?`, args...)
}

// LoadActive returns plays of serverID that were active when Waywatch stopped.
func (s *Store) LoadActive(ctx context.Context, serverID int64) ([]*Play, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, COALESCE(p.media_user_id,0), p.remote_session_id, COALESCE(u.remote_id,''), p.user_name, p.profile_name, COALESCE(d.remote_id,''),
		p.device_name, p.client, p.app_version, p.ip_address, p.item_remote_id, p.item_type, p.title, p.series_title,
		p.season_number, p.episode_number, p.year, p.library_remote_id, COALESCE(p.media_duration_ms,0),
		p.started_at, p.last_seen_at, p.start_position_ms, p.last_position_ms, p.max_position_ms, p.watched_ms, p.paused_ms,
		p.pause_count, p.seek_count, p.state, p.play_method
		FROM plays p LEFT JOIN media_users u ON u.id=p.media_user_id LEFT JOIN devices d ON d.id=p.device_id
		WHERE p.server_id=? AND p.state<>'ended'`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Play
	for rows.Next() {
		p := &Play{ServerID: serverID}
		var season, episode, year sql.NullInt64
		var started, lastSeen int64
		var itemType, state, method string
		if err := rows.Scan(&p.DBID, &p.MediaUserID, &p.SessionID, &p.UserID, &p.UserName, &p.ProfileName, &p.DeviceID, &p.DeviceName, &p.Client, &p.ClientVersion,
			&p.RemoteAddress, &p.Item.ID, &itemType, &p.Item.Title, &p.Item.SeriesTitle, &season, &episode, &year, &p.Item.LibraryID,
			&p.Item.DurationMS, &started, &lastSeen, &p.StartPositionMS, &p.LastPositionMS, &p.MaxPositionMS, &p.WatchedMS, &p.PausedMS,
			&p.PauseCount, &p.SeekCount, &state, &method); err != nil {
			return nil, err
		}
		p.Item.Type = providers.ItemType(itemType)
		p.Item.SeasonNumber = intPtr(season)
		p.Item.EpisodeNumber = intPtr(episode)
		p.Item.Year = intPtr(year)
		p.StartedAt = time.UnixMilli(started).UTC()
		p.LastSeenAt = time.UnixMilli(lastSeen).UTC()
		p.State = providers.PlayState(state)
		p.Method = providers.PlayMethod(method)
		out = append(out, p)
	}
	return out, rows.Err()
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}
