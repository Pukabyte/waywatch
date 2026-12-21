package silo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Local reads of users, libraries and finished-play history. The rows are
// turned into the same wire structs the API path decodes (adminUser, library,
// historyEntry) and mapped by the same functions (userOf, libraryOf,
// historyEntry.play), so shapes match by construction.

// ---------------------------------------------------------------- users

type userRow struct {
	ID         int64
	Username   string
	Role       string
	Enabled    bool
	LastActive *time.Time
}

// adminUserOf is the API's account shape for a row: id as decimal text, the
// role folded to admin or user the way roleOf does, last_active_at when the
// account has activity.
func adminUserOf(r userRow) adminUser {
	role := "user"
	if r.Role == "admin" {
		role = "admin"
	}
	u := adminUser{ID: strconv.FormatInt(r.ID, 10), Username: r.Username, Role: role, Enabled: r.Enabled}
	if r.LastActive != nil {
		t := r.LastActive.UTC()
		u.LastActiveAt = &t
	}
	return u
}

// localUsers pages accounts by id (Silo's own order and key).
func (p *Provider) localUsers(ctx context.Context) ([]providers.User, error) {
	var out []providers.User
	err := p.local.use(ctx, "users", usersSchema, func(db *sql.DB) error {
		var after int64
		for range maxPages * 20 {
			rs, err := db.QueryContext(ctx, `
				SELECT u.id::bigint, u.username, u.role, u.enabled, a.last_active_at
				FROM users u LEFT JOIN user_last_activity a ON a.user_id = u.id
				WHERE u.id > $1 ORDER BY u.id LIMIT $2`, after, localMaxLimit)
			if err != nil {
				return err
			}
			n := 0
			for rs.Next() {
				var r userRow
				var last sql.NullTime
				if err := rs.Scan(&r.ID, &r.Username, &r.Role, &r.Enabled, &last); err != nil {
					rs.Close()
					return err
				}
				if last.Valid {
					t := last.Time
					r.LastActive = &t
				}
				out = append(out, userOf(adminUserOf(r)))
				after, n = r.ID, n+1
			}
			err = rs.Err()
			rs.Close()
			if err != nil {
				return err
			}
			if n < localMaxLimit {
				return nil
			}
			p.local.touch()
			if err := p.local.wait(ctx); err != nil {
				return err
			}
		}
		return errors.New("more accounts than one read covers")
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ---------------------------------------------------------------- libraries

type libraryRow struct {
	ID      int
	Name    string
	Type    string
	Enabled bool
}

// libraryOf converts a stored library to the API's shape (id as decimal text).
func libraryOf(r libraryRow) library {
	return library{ID: strconv.Itoa(r.ID), Name: r.Name, Type: r.Type}
}

// countsLibrary reports whether the item listing covers a library kind, so a
// count of listed items means something. Books and music are not listed.
func countsLibrary(kind string) bool {
	return kind == "movies" || kind == "tvshows" || kind == "mixed"
}

const (
	moviesInLibrarySQL = `SELECT count(*) FROM media_item_libraries sel
		JOIN media_items p ON p.content_id = sel.content_id
		WHERE sel.media_folder_id = $1 AND p.type IN ('movie', 'series')`
	episodesInLibrarySQL = `SELECT count(*) FROM episode_libraries sel
		JOIN episodes p ON p.content_id = sel.episode_id
		JOIN media_items s ON s.content_id = p.series_id AND s.type = 'series'
		WHERE sel.media_folder_id = $1`
)

// localLibraries lists libraries in Silo's order (sort_order, id) like the
// API, and adds an item count (what the item listing returns for the library)
// to enabled movie and series libraries, which the API does not report.
func (p *Provider) localLibraries(ctx context.Context) ([]providers.Library, error) {
	var out []providers.Library
	err := p.local.use(ctx, "libraries", libraryListSchema, func(db *sql.DB) error {
		rs, err := db.QueryContext(ctx, `SELECT id::int, name, type, coalesce(enabled, true) FROM media_folders ORDER BY sort_order, id`)
		if err != nil {
			return err
		}
		var rows []libraryRow
		for rs.Next() {
			var r libraryRow
			if err := rs.Scan(&r.ID, &r.Name, &r.Type, &r.Enabled); err != nil {
				rs.Close()
				return err
			}
			rows = append(rows, r)
		}
		err = rs.Err()
		rs.Close()
		if err != nil {
			return err
		}
		out = make([]providers.Library, 0, len(rows))
		for _, r := range rows {
			l := libraryOf(r)
			lib := providers.Library{ID: l.ID, Name: l.Name, Kind: libraryKind(l.Type)}
			if r.Enabled && countsLibrary(lib.Kind) {
				p.local.touch()
				if err := p.local.wait(ctx); err != nil {
					return err
				}
				var movies, episodes int64
				if err := db.QueryRowContext(ctx, moviesInLibrarySQL, r.ID).Scan(&movies); err != nil {
					return err
				}
				if err := db.QueryRowContext(ctx, episodesInLibrarySQL, r.ID).Scan(&episodes); err != nil {
					return err
				}
				n := movies + episodes
				lib.ItemCount = &n
			}
			out = append(out, lib)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ---------------------------------------------------------------- history

// historyPageSize is the rows per history query (Silo's API page size).
const historyPageSize = pageLimit

// historySelectSQL is Silo's own admin history projection (internal/api/
// handlers/admin_playback_history.go) cut down to the columns Waywatch
// stores. Joins are by primary key.
const historySelectSQL = `
	SELECT h.session_id, h.user_id::bigint, COALESCE(u.username, ''),
		COALESCE(NULLIF(h.profile_name, ''), h.profile_id),
		h.media_item_id,
		COALESCE(ep.title, mi.title, ''),
		COALESCE(CASE WHEN ep.content_id IS NOT NULL THEN 'episode' ELSE mi.type END, ''),
		h.play_method, h.started_at, h.ended_at, h.watched_seconds, h.duration_seconds, h.completed,
		CASE WHEN h.measured THEN h.played_seconds END, h.measured,
		CASE WHEN h.measured THEN h.paused_seconds END,
		host(h.client_ip), h.device_id, h.device_platform, h.client_name, h.client_version,
		h.video_decision, h.audio_decision, h.end_reason,
		COALESCE(sm.title, ''), ep.season_number::int, ep.episode_number::int,
		h.target_video_codec, h.target_resolution, h.target_audio_codec, h.target_audio_channels::int,
		h.output_container, h.target_bitrate_kbps::bigint, h.transcode_hw_accel,
		to_json(h.adaptation_reasons)::text,
		NULLIF(BTRIM(COALESCE(mf.codec_video, '')), ''), NULLIF(BTRIM(COALESCE(mf.resolution, '')), ''),
		NULLIF(BTRIM(COALESCE(mf.codec_audio, '')), ''), mf.audio_channels::int,
		h.audio_track_index::int, COALESCE(mf.audio_tracks::text, '[]'),
		NULLIF(BTRIM(COALESCE(mf.container, '')), ''), mf.bitrate::bigint, mf.hdr,
		NULLIF(BTRIM(COALESCE(mf.video_tracks->0->>'video_range_type', '')), ''),
		mf.media_folder_id::int
	FROM admin_playback_history h
	LEFT JOIN users u ON u.id = h.user_id
	LEFT JOIN media_items mi ON mi.content_id = h.media_item_id
	LEFT JOIN episodes ep ON ep.content_id = h.media_item_id
	LEFT JOIN media_items sm ON sm.content_id = ep.series_id
	LEFT JOIN media_files mf ON mf.id = COALESCE(h.effective_media_file_id, h.media_file_id)`

// historyPageSQL is one page, newest ended first (the (ended_at DESC) index).
// $1 = limit, then optional $2 = since (started_at >=), then the key
// ($ended_at, $session_id) of the last row of the previous page.
func historyPageSQL(since, keyed bool) string {
	var conds []string
	n := 1
	if since {
		n++
		conds = append(conds, fmt.Sprintf("h.started_at >= $%d", n))
	}
	if keyed {
		conds = append(conds, fmt.Sprintf("(h.ended_at, h.session_id) < ($%d, $%d)", n+1, n+2))
	}
	q := historySelectSQL
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	return q + " ORDER BY h.ended_at DESC, h.session_id DESC LIMIT $1"
}

// histRaw is one scanned history row before it becomes a historyEntry.
type histRaw struct {
	SessionID, Username, ProfileName        string
	UserID                                  int64
	MediaItemID, MediaTitle, MediaType      string
	PlayMethod                              string
	StartedAt, EndedAt                      time.Time
	EndPosition                             float64
	Duration, Played, Paused                sql.NullFloat64
	Completed, Measured                     bool
	ClientIP, DeviceID, DevicePlatform      sql.NullString
	ClientName, ClientVersion               sql.NullString
	VideoDecision, AudioDecision, EndReason sql.NullString
	SeriesTitle                             string
	Season, Episode                         sql.NullInt64
	TargetVideoCodec, TargetResolution      sql.NullString
	TargetAudioCodec                        sql.NullString
	TargetAudioChannels                     sql.NullInt64
	OutputContainer                         sql.NullString
	TargetBitrateKbps                       sql.NullInt64
	TranscodeHWAccel                        sql.NullString
	AdaptationReasons                       sql.NullString
	SourceVideoCodec, SourceResolution      sql.NullString
	SourceAudioCodec                        sql.NullString
	SourceAudioChannels, AudioTrackIndex    sql.NullInt64
	AudioTracks                             string
	SourceContainer                         sql.NullString
	SourceBitrateKbps                       sql.NullInt64
	SourceHDR                               sql.NullBool
	SourceRangeType                         sql.NullString
	LibraryID                               sql.NullInt64
}

func (r *histRaw) dest() []any {
	return []any{&r.SessionID, &r.UserID, &r.Username, &r.ProfileName, &r.MediaItemID, &r.MediaTitle, &r.MediaType,
		&r.PlayMethod, &r.StartedAt, &r.EndedAt, &r.EndPosition, &r.Duration, &r.Completed, &r.Played, &r.Measured, &r.Paused,
		&r.ClientIP, &r.DeviceID, &r.DevicePlatform, &r.ClientName, &r.ClientVersion,
		&r.VideoDecision, &r.AudioDecision, &r.EndReason,
		&r.SeriesTitle, &r.Season, &r.Episode,
		&r.TargetVideoCodec, &r.TargetResolution, &r.TargetAudioCodec, &r.TargetAudioChannels,
		&r.OutputContainer, &r.TargetBitrateKbps, &r.TranscodeHWAccel,
		&r.AdaptationReasons,
		&r.SourceVideoCodec, &r.SourceResolution, &r.SourceAudioCodec, &r.SourceAudioChannels,
		&r.AudioTrackIndex, &r.AudioTracks,
		&r.SourceContainer, &r.SourceBitrateKbps, &r.SourceHDR, &r.SourceRangeType,
		&r.LibraryID}
}

func nstr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	v := s.String
	return &v
}

func nint(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func nint64(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func nfloat(f sql.NullFloat64) *float64 {
	if !f.Valid {
		return nil
	}
	v := f.Float64
	return &v
}

// adaptationOrder is Silo's closed vocabulary of adaptation reasons in the
// order it reports them (internal/playback/adaptation_reasons_v3.go).
var adaptationOrder = []string{
	"video_codec_unsupported", "video_capability_unconfirmed", "dynamic_range_unsupported", "resolution_limit",
	"bandwidth_limit", "buffering", "bandwidth_cap", "server_bitrate_limit", "quality_selected", "subtitle_burn_in",
	"direct_play_failed", "audio_codec_unsupported", "audio_channels_unsupported", "device_workaround",
	"audio_track_selection", "container_unsupported", "subtitle_unsupported",
}

// normalizeReasons keeps the known reasons, once each, in vocabulary order.
func normalizeReasons(in []string) []string {
	var out []string
	for _, r := range adaptationOrder {
		if slices.Contains(in, r) {
			out = append(out, r)
		}
	}
	return out
}

// historyEntryOf rebuilds the API's AdminPlaybackHistoryEntry from a row,
// including the post-processing Silo applies after its query: the selected
// audio track overrides the file-level audio codec and channels, the source
// bitrate is normalised to kbps, and a direct play carries no reasons.
func historyEntryOf(r histRaw) (historyEntry, error) {
	e := historyEntry{
		SessionID: r.SessionID, UserID: strconv.FormatInt(r.UserID, 10), Username: r.Username,
		ProfileName: &r.ProfileName, MediaItemID: r.MediaItemID, MediaTitle: r.MediaTitle, MediaType: r.MediaType,
		SeriesTitle: &r.SeriesTitle, SeasonNumber: nint(r.Season), EpisodeNumber: nint(r.Episode),
		StartedAt: r.StartedAt.UTC(), Completed: &r.Completed, EndPositionSeconds: &r.EndPosition,
		DurationSeconds: nfloat(r.Duration), Measured: r.Measured, PlayedSeconds: nfloat(r.Played), PausedSeconds: nfloat(r.Paused),
		EndReason: nstr(r.EndReason), ClientName: nstr(r.ClientName), ClientVersion: nstr(r.ClientVersion),
		ClientIP: nstr(r.ClientIP), DeviceID: nstr(r.DeviceID), DevicePlatform: nstr(r.DevicePlatform),
		PlayMethod: r.PlayMethod, VideoDecision: nstr(r.VideoDecision), AudioDecision: nstr(r.AudioDecision),
		SourceVideoCodec: nstr(r.SourceVideoCodec), SourceResolution: nstr(r.SourceResolution),
		SourceAudioCodec: nstr(r.SourceAudioCodec), SourceContainer: nstr(r.SourceContainer),
		SourceVideoRange: nstr(r.SourceRangeType), SourceAudioCh: nint(r.SourceAudioChannels),
		TargetVideoCodec: nstr(r.TargetVideoCodec), TargetAudioCodec: nstr(r.TargetAudioCodec),
		TargetResolution: nstr(r.TargetResolution), TargetAudioCh: nint(r.TargetAudioChannels),
		TargetBitrateKbps: nint64(r.TargetBitrateKbps), TranscodeHWAccel: nstr(r.TranscodeHWAccel),
		OutputContainer: nstr(r.OutputContainer),
	}
	if r.SourceHDR.Valid {
		h := r.SourceHDR.Bool
		e.SourceHDR = &h
	}
	end := r.EndedAt.UTC()
	e.EndedAt = &end
	if r.LibraryID.Valid && r.LibraryID.Int64 > 0 {
		id := strconv.FormatInt(r.LibraryID.Int64, 10)
		e.LibraryID = &id
	}
	// applySelectedHistoryAudioTrack
	if r.AudioTrackIndex.Valid && r.AudioTracks != "" && r.AudioTracks != "[]" {
		var tracks []audioTrack
		if err := json.Unmarshal([]byte(r.AudioTracks), &tracks); err == nil && len(tracks) > 0 {
			t := tracks[0]
			if i := int(r.AudioTrackIndex.Int64); i >= 0 && i < len(tracks) {
				t = tracks[i]
			} else {
				for _, c := range tracks {
					if c.Default {
						t = c
						break
					}
				}
			}
			if c := strings.TrimSpace(t.Codec); c != "" {
				e.SourceAudioCodec = &c
			}
			if t.Channels > 0 {
				ch := t.Channels
				e.SourceAudioCh = &ch
			}
		}
	}
	if r.SourceBitrateKbps.Valid {
		v := r.SourceBitrateKbps.Int64
		if v > 10_000_000 {
			v /= 1000
		}
		if v > 0 {
			e.SourceBitrateKbps = &v
		}
	}
	if r.PlayMethod != "direct" && r.PlayMethod != "direct_play" && r.AdaptationReasons.Valid {
		var reasons []string
		if err := json.Unmarshal([]byte(r.AdaptationReasons.String), &reasons); err != nil {
			return e, fmt.Errorf("adaptation reasons of %s: %w", r.SessionID, err)
		}
		e.AdaptationReasons = normalizeReasons(reasons)
	}
	return e, nil
}

// localImportHistory streams finished plays newest first with keyset paging on
// (ended_at, session_id), like the API. If it fails part way the caller falls
// back to the API, which re-emits the rows already sent; history rows are
// keyed ("silo:<session>"), so the importer drops the repeats.
func (p *Provider) localImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	var emitErr error
	err := p.local.use(ctx, "history", historySchema, func(db *sql.DB) error {
		var lastEnd time.Time
		var lastID string
		for range historyMaxPages {
			if err := ctx.Err(); err != nil {
				return err
			}
			args := []any{historyPageSize}
			if !opts.Since.IsZero() {
				args = append(args, opts.Since.UTC())
			}
			keyed := lastID != ""
			if keyed {
				args = append(args, lastEnd, lastID)
			}
			rs, err := db.QueryContext(ctx, historyPageSQL(!opts.Since.IsZero(), keyed), args...)
			if err != nil {
				return err
			}
			n := 0
			for rs.Next() {
				var r histRaw
				if err := rs.Scan(r.dest()...); err != nil {
					rs.Close()
					return err
				}
				n++
				lastEnd, lastID = r.EndedAt, r.SessionID
				e, err := historyEntryOf(r)
				if err == nil {
					var h providers.HistoricalPlay
					if h, err = e.play(); err == nil {
						if err := emit(h); err != nil {
							rs.Close()
							emitErr = err
							return nil // the database is fine; the caller stopped the import
						}
						continue
					}
				}
				if opts.RowError != nil {
					opts.RowError("session "+r.SessionID, err)
				}
			}
			err = rs.Err()
			rs.Close()
			if err != nil {
				return err
			}
			if n < historyPageSize {
				return nil
			}
			p.local.touch()
			if err := p.local.wait(ctx); err != nil {
				return err
			}
		}
		return errors.New("silo: playback history has more pages than one import reads")
	})
	if emitErr != nil {
		return &emitFailure{emitErr}
	}
	return err
}

// emitFailure marks an error that came from the caller's emit callback. It is
// not a database failure, so the import is not retried through the API.
type emitFailure struct{ error }

func (e *emitFailure) Unwrap() error { return e.error }
