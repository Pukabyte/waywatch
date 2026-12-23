package silo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Local reads of the library listing and of recently added items from Silo's
// PostgreSQL database.
//
// The rows are rebuilt as the same catalogFullItem / catalogItem the API
// returns and run through mapCatalogItem / mediaItemOf, so shapes match the
// API path by construction. The ids are the API's: content_id is the stored
// text key (for example movie-tmdb-949) and library ids are media_folders.id
// printed as decimal text. The page query is a port of Silo's own
// ListAdminCatalogItems (internal/catalog/admin_item_listing.go): content_id
// keyset order, one membership probe per row, no OFFSET.

// queryer is the part of *sql.DB the readers use.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// localCursorSource marks a library cursor produced by the local reader. API
// cursors are signed by Silo and cannot be continued locally, nor can a local
// cursor be continued by the API.
const localCursorSource = "pg"

func encodeLocalCursor(lastContentID string) string {
	return url.Values{"v": {"1"}, "src": {localCursorSource}, "l": {lastContentID}}.Encode()
}

// decodeLocalCursor reports whether c is a local cursor and its position.
func decodeLocalCursor(c string) (after string, local bool, err error) {
	if c == "" {
		return "", false, nil
	}
	v, perr := url.ParseQuery(c)
	if perr != nil || v.Get("src") != localCursorSource {
		return "", false, nil
	}
	if v.Get("v") != "1" || v.Get("l") == "" || len(v.Get("l")) > 1024 {
		return "", true, errors.New("unrecognized cursor")
	}
	return v.Get("l"), true, nil
}

type catRow struct {
	ContentID, Type, Title string
	Year                   int
	IMDb, TMDb, TVDb       string
	SeriesID, SeriesTitle  string
	Season, Episode        *int
	Genres                 []string
	AddedAt                time.Time
	LibraryIDs             []int
}

type fileRow struct {
	Owner                    string
	Folder                   int
	Resolution               string
	CodecVideo, CodecAudio   string
	HDR                      bool
	Container                string
	BitrateKbps              int
	Size                     int64
	VideoTracks, AudioTracks []byte
}

// Column lists of the two table branches. Both produce the same column types
// so they can be UNIONed.
const (
	movieCols = `p.content_id, p.type, p.title, coalesce(p.year, 0),
		coalesce(p.imdb_id::text, ''), coalesce(p.tmdb_id::text, ''), coalesce(p.tvdb_id::text, ''),
		''::text AS series_id, ''::text AS series_title, NULL::int AS season_number, NULL::int AS episode_number,
		to_json(p.genres)::text AS genres`
	episodeCols = `p.content_id, 'episode'::text, coalesce(p.title, ''), coalesce(extract(year FROM p.air_date)::int, 0),
		coalesce(p.imdb_id::text, ''), coalesce(p.tmdb_id::text, ''), coalesce(p.tvdb_id::text, ''),
		p.series_id::text, s.title, p.season_number::int, p.episode_number::int,
		NULL::text`
	episodeSeriesJoin = " JOIN media_items s ON s.content_id = p.series_id AND s.type = 'series'"
)

// catalogBranch is one table pair of Silo's listing: the parent row (alias p),
// its membership table and that table's id column. Each branch walks a
// primary key in order (or the library's membership index) and reads the
// row's memberships through one lateral probe.
//
// Parameters: $1 is the lower bound (content_id for a page, an instant for a
// recent window) and $2 the row limit; $3 is the library id when library is set.
// since is the number of a parameter holding an instant (0 for none): only rows
// whose item row, library membership or present files changed at or after it
// are kept. fileID is the media_files column that owns the parent row.
func catalogBranch(columns, parent, membership, idColumn, join string, library, recent bool, since int, fileID, fileFilter string, conditions ...string) string {
	from, key := parent+" p", "p.content_id"
	addedAt := "min(l.first_seen_at)"
	if since > 0 && !recent {
		from = changedCatalogCandidates(parent, membership, idColumn, library, since, fileID, fileFilter) +
			" JOIN " + parent + " p ON p.content_id = changed.changed_id"
	}
	if library {
		if since > 0 && !recent {
			from = membership + " sel JOIN " + changedCatalogCandidates(parent, membership, idColumn, library, since, fileID, fileFilter) +
				" ON changed.changed_id = sel." + idColumn + " JOIN " + parent + " p ON p.content_id = sel." + idColumn
		} else {
			from = membership + " sel JOIN " + parent + " p ON p.content_id = sel." + idColumn
		}
		key = "sel." + idColumn
		conditions = append(conditions, "sel.media_folder_id = $3")
		addedAt += " FILTER (WHERE l.media_folder_id = $3)"
	}
	from += join
	conditions = append(conditions, "m.added_at IS NOT NULL")
	if since > 0 {
		conditions = append(conditions, fmt.Sprintf("(changed.item_changed OR m.added_at >= $%d OR changed.file_changed)", since))
	}
	order := key
	if recent {
		conditions = append(conditions, "m.added_at >= $1")
		if library {
			conditions = append(conditions, "sel.first_seen_at >= $1")
		} else {
			conditions = append(conditions, "p.content_id IN (SELECT a."+idColumn+" FROM "+membership+" a WHERE a.first_seen_at >= $1)")
		}
		order = "m.added_at DESC, " + key
	} else {
		conditions = append(conditions, key+" > $1")
	}
	return fmt.Sprintf(`(SELECT %[1]s, m.added_at, array_to_json(m.library_ids)::text AS library_ids
		FROM %[2]s
		CROSS JOIN LATERAL (
			SELECT %[3]s AS added_at, array_agg(l.media_folder_id ORDER BY l.media_folder_id) AS library_ids
			FROM %[4]s l JOIN media_folders f ON f.id = l.media_folder_id AND f.enabled
			WHERE l.%[5]s = p.content_id
		) m
		WHERE %[6]s
		ORDER BY %[7]s
		LIMIT $2)`, columns, from, addedAt, membership, idColumn, strings.Join(conditions, " AND "), order)
}

// changedCatalogCandidates finds rows changed by one of the three catalog
// sources before the enabled-library aggregation runs. Membership candidates
// are intentionally a superset: catalogBranch retains its original min()
// boundary, so a later secondary-library addition cannot leak into a page.
func changedCatalogCandidates(parent, membership, idColumn string, library bool, since int, fileID, fileFilter string) string {
	membershipScope := ""
	if library {
		membershipScope = " AND l.media_folder_id = $3"
	}
	return fmt.Sprintf(`(
		SELECT changed_id, bool_or(item_changed) AS item_changed, bool_or(file_changed) AS file_changed
		FROM (
			SELECT p.content_id AS changed_id, TRUE AS item_changed, FALSE AS file_changed
			FROM %[1]s p WHERE p.updated_at >= $%[5]d AND p.content_id > $1
			UNION ALL
			SELECT l.%[3]s AS changed_id, FALSE AS item_changed, FALSE AS file_changed
			FROM %[2]s l JOIN media_folders f ON f.id = l.media_folder_id AND f.enabled
			WHERE l.first_seen_at >= $%[5]d AND l.%[3]s > $1%[6]s
			UNION ALL
			SELECT %[4]s AS changed_id, FALSE AS item_changed, TRUE AS file_changed
			FROM media_files mf
			WHERE mf.updated_at >= $%[5]d AND %[4]s > $1 AND mf.missing_since IS NULL AND mf.extra_id IS NULL%[7]s
		) candidates
		GROUP BY changed_id
	) changed`, parent, membership, idColumn, fileID, since, membershipScope, fileFilter)
}

// catalogPageSQL is one content_id-ordered page of movies, series and
// episodes: $1 = after, $2 = limit+1, $3 = library id when library is set.
// With since set (an instant, bound after those) only changed rows are listed.
func catalogPageSQL(library, since bool) string {
	n := 0
	if since {
		n = 3
		if library {
			n = 4
		}
	}
	return `SELECT * FROM (` +
		catalogBranch(movieCols, "media_items", "media_item_libraries", "content_id", "", library, false, n,
			"mf.content_id", " AND mf.episode_id IS NULL", "p.type IN ('movie', 'series')") +
		"\nUNION ALL\n" +
		catalogBranch(episodeCols, "episodes", "episode_libraries", "episode_id", episodeSeriesJoin, library, false, n,
			"mf.episode_id", "") +
		`) page ORDER BY content_id COLLATE "C" LIMIT $2`
}

// recentSQL is the newest movies and episodes first seen at or after $1:
// $2 = limit. It lists every library.
func recentSQL() string {
	return `SELECT * FROM (` +
		catalogBranch(movieCols, "media_items", "media_item_libraries", "content_id", "", false, true, 0, "", "", "p.type = 'movie'") +
		"\nUNION ALL\n" +
		catalogBranch(episodeCols, "episodes", "episode_libraries", "episode_id", episodeSeriesJoin, false, true, 0, "", "") +
		`) page ORDER BY added_at DESC, content_id COLLATE "C" LIMIT $2`
}

func scanCatRows(rows *sql.Rows) ([]catRow, error) {
	defer rows.Close()
	var out []catRow
	for rows.Next() {
		var r catRow
		var season, episode sql.NullInt64
		var genres, libs sql.NullString
		if err := rows.Scan(&r.ContentID, &r.Type, &r.Title, &r.Year, &r.IMDb, &r.TMDb, &r.TVDb,
			&r.SeriesID, &r.SeriesTitle, &season, &episode, &genres, &r.AddedAt, &libs); err != nil {
			return nil, err
		}
		if season.Valid {
			n := int(season.Int64)
			r.Season = &n
		}
		if episode.Valid {
			n := int(episode.Int64)
			r.Episode = &n
		}
		if genres.Valid && genres.String != "" && genres.String != "null" {
			if err := json.Unmarshal([]byte(genres.String), &r.Genres); err != nil {
				return nil, fmt.Errorf("genres of %s: %w", r.ContentID, err)
			}
		}
		if libs.Valid && libs.String != "" && libs.String != "null" {
			if err := json.Unmarshal([]byte(libs.String), &r.LibraryIDs); err != nil {
				return nil, fmt.Errorf("libraries of %s: %w", r.ContentID, err)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadVersions reads the present, non-extra files in enabled libraries of the
// page's movies and episodes, as Silo's attachAdminCatalogVersions does. A
// multi-episode file belongs to its first episode.
func loadVersions(ctx context.Context, db queryer, rows []catRow) (map[string][]catalogVersion, error) {
	movies, episodes := []string{}, []string{}
	for _, r := range rows {
		switch r.Type {
		case "movie":
			movies = append(movies, r.ContentID)
		case "episode":
			episodes = append(episodes, r.ContentID)
		}
	}
	out := map[string][]catalogVersion{}
	if len(movies)+len(episodes) == 0 {
		return out, nil
	}
	rs, err := db.QueryContext(ctx, `
		SELECT coalesce(mf.episode_id, mf.content_id), mf.media_folder_id::int,
			coalesce(mf.resolution, ''), coalesce(mf.codec_video, ''), coalesce(mf.codec_audio, ''),
			coalesce(mf.hdr, false), coalesce(mf.container, ''),
			coalesce(mf.bitrate, 0)::bigint, coalesce(mf.file_size, 0)::bigint,
			mf.video_tracks::text, mf.audio_tracks::text
		FROM media_files mf
		JOIN media_folders f ON f.id = mf.media_folder_id AND f.enabled
		WHERE mf.missing_since IS NULL AND mf.extra_id IS NULL
			AND (mf.episode_id = ANY($1::text[]) OR (mf.content_id = ANY($2::text[]) AND mf.episode_id IS NULL))
		ORDER BY mf.id`, episodes, movies)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var f fileRow
		var vt, at sql.NullString
		var br, size int64
		if err := rs.Scan(&f.Owner, &f.Folder, &f.Resolution, &f.CodecVideo, &f.CodecAudio, &f.HDR, &f.Container, &br, &size, &vt, &at); err != nil {
			return nil, err
		}
		f.BitrateKbps, f.Size = int(br), size
		f.VideoTracks, f.AudioTracks = []byte(vt.String), []byte(at.String)
		v, err := versionOf(f)
		if err != nil {
			return nil, err
		}
		out[f.Owner] = append(out[f.Owner], v)
	}
	return out, rs.Err()
}

// loadCast reads actors and guest stars (person kinds 1 and 5) of the page's
// movies and series in credit order, like Silo's attachAdminCatalogCredits
// followed by its cast/crew split.
func loadCast(ctx context.Context, db queryer, rows []catRow) (map[string][]castCredit, error) {
	ids := []string{}
	for _, r := range rows {
		if r.Type != "episode" {
			ids = append(ids, r.ContentID)
		}
	}
	out := map[string][]castCredit{}
	if len(ids) == 0 {
		return out, nil
	}
	rs, err := db.QueryContext(ctx, `
		SELECT ip.content_id, p.name
		FROM item_people ip
		JOIN people p ON p.id = ip.person_id
		WHERE ip.content_id = ANY($1::text[]) AND ip.kind IN (1, 5)
		ORDER BY ip.kind, ip.sort_order, ip.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var owner, name string
		if err := rs.Scan(&owner, &name); err != nil {
			return nil, err
		}
		out[owner] = append(out[owner], castCredit{Name: name})
	}
	return out, rs.Err()
}

// audioTrack and videoTrack are the stored per-file track JSON fields Silo's
// catalog listing reads (models.AudioTrack, models.VideoTrack).
type audioTrack struct {
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Default  bool   `json:"default"`
}

type videoTrack struct {
	Codec          string `json:"codec"`
	DolbyVision    string `json:"dolby_vision"`
	DVProfile      int    `json:"dv_profile"`
	HDR10Plus      bool   `json:"hdr10_plus"`
	VideoRange     string `json:"video_range"`
	VideoRangeType string `json:"video_range_type"`
	ColorTransfer  string `json:"color_transfer"`
}

// versionOf ports adminCatalogVersion: video facts come from the primary
// video track, audio facts from the track playback picks without a language
// preference, and file columns fill what the tracks lack.
func versionOf(f fileRow) (catalogVersion, error) {
	v := catalogVersion{
		LibraryID: strconv.Itoa(f.Folder), Resolution: f.Resolution, CodecVideo: f.CodecVideo, CodecAudio: f.CodecAudio,
		Container: f.Container, BitrateKbps: int64(f.BitrateKbps), FileSize: f.Size,
	}
	var vts []videoTrack
	if t := strings.TrimSpace(string(f.VideoTracks)); t != "" && t != "null" {
		if err := json.Unmarshal(f.VideoTracks, &vts); err != nil {
			return v, fmt.Errorf("video tracks: %w", err)
		}
	}
	var ats []audioTrack
	if t := strings.TrimSpace(string(f.AudioTracks)); t != "" && t != "null" {
		if err := json.Unmarshal(f.AudioTracks, &ats); err != nil {
			return v, fmt.Errorf("audio tracks: %w", err)
		}
	}
	if len(vts) > 0 {
		if vts[0].Codec != "" {
			v.CodecVideo = vts[0].Codec
		}
		v.DynamicRange = dynamicRangeOfTrack(vts[0])
	}
	if v.DynamicRange == "" && f.HDR {
		v.DynamicRange = "hdr_unknown"
	}
	if len(ats) > 0 {
		if c := ats[defaultAudioTrack(ats)].Codec; c != "" {
			v.CodecAudio = c
		}
	}
	return v, nil
}

// dynamicRangeOfTrack ports tonemap.DynamicRangeForVideoTrack.
func dynamicRangeOfTrack(t videoTrack) string {
	if t.DVProfile > 0 || strings.Contains(strings.ToLower(t.VideoRangeType), "dovi") || strings.Contains(strings.ToLower(t.DolbyVision), "dolby") {
		return "dolby_vision"
	}
	rt := strings.ToLower(t.VideoRangeType)
	if t.HDR10Plus || strings.Contains(rt, "hdr10plus") || strings.Contains(rt, "hdr10+") {
		return "hdr10_plus"
	}
	joined := strings.ToLower(strings.Join([]string{t.VideoRange, t.VideoRangeType, t.ColorTransfer}, " "))
	if strings.Contains(joined, "hlg") || strings.Contains(joined, "arib-std-b67") {
		return "hlg"
	}
	if strings.Contains(joined, "hdr") || strings.Contains(joined, "smpte2084") || strings.Contains(joined, "pq") {
		return "hdr10"
	}
	if strings.TrimSpace(joined) == "" {
		return ""
	}
	return "sdr"
}

// defaultAudioTrack ports mediatrack.SelectAudioTrack with no language or
// series preference (what the admin listing uses): decodable tracks only while
// the file has some, then the file's default track, else the first.
func defaultAudioTrack(tracks []audioTrack) int {
	codec := func(i int) string { return strings.ToLower(strings.TrimSpace(tracks[i].Codec)) }
	var decodable []int
	for i := range tracks {
		// An unnamed codec is undecodable: either another track names one, or
		// none does and the file-level codec (not consulted here) is empty.
		switch c := codec(i); {
		case c == "unknown", c == "":
		default:
			decodable = append(decodable, i)
		}
	}
	pool := decodable
	if len(decodable) == 0 || len(decodable) == len(tracks) {
		pool = make([]int, len(tracks))
		for i := range pool {
			pool[i] = i
		}
	}
	for _, i := range pool {
		if tracks[i].Default {
			return i
		}
	}
	return pool[0]
}

// catalogItemOf rebuilds the API's AdminCatalogItem from a row.
func catalogItemOf(r catRow, versions []catalogVersion, cast []castCredit) catalogFullItem {
	it := catalogFullItem{
		catalogItem: catalogItem{
			ContentID: r.ContentID, Type: r.Type, Title: r.Title, AddedAt: r.AddedAt.UTC(),
			SeriesTitle: r.SeriesTitle, SeasonNumber: r.Season, EpisodeNumber: r.Episode,
		},
		SeriesID: r.SeriesID, Genres: r.Genres, Cast: cast,
		IMDbID: r.IMDb, TMDbID: r.TMDb, TVDbID: r.TVDb, Versions: versions,
	}
	if r.Year > 0 {
		y := r.Year
		it.Year = &y
	}
	for _, id := range r.LibraryIDs {
		it.LibraryIDs = append(it.LibraryIDs, strconv.Itoa(id))
	}
	return it
}

// libraryArg parses the request's library id, which Silo prints as a decimal
// integer. 0 means every library.
func libraryArg(id string) (int, error) {
	if id == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return 0, errors.New("library id is not a Silo library id")
	}
	return n, nil
}

// localLibraryItems returns one page of the library listing from the database.
func (p *Provider) localLibraryItems(ctx context.Context, req providers.LibraryItemsRequest, after string, limit int) (page providers.LibraryItemsPage, err error) {
	started := time.Now()
	defer func() {
		providers.ObserveResult(p.cfg.Observer, "library_items", providers.OperationSourceLocalDB, started, err)
	}()
	lib, err := libraryArg(req.LibraryID)
	if err != nil {
		return page, fmt.Errorf("local read refused: %w", err)
	}
	if limit <= 0 || limit > localMaxLimit {
		limit = pageLimit
	}
	feature, schema := "items", itemsSchema
	since := !req.ChangedSince.IsZero()
	if since {
		feature, schema = "items-since", itemsSinceSchema
	}
	err = p.local.use(ctx, feature, schema, func(db *sql.DB) error {
		args := []any{after, limit + 1}
		if lib > 0 {
			args = append(args, lib)
		}
		if since {
			args = append(args, req.ChangedSince.UTC())
		}
		rs, err := db.QueryContext(ctx, catalogPageSQL(lib > 0, since), args...)
		if err != nil {
			return err
		}
		rows, err := scanCatRows(rs)
		if err != nil {
			return err
		}
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		p.local.touch()
		if err := p.local.wait(ctx); err != nil {
			return err
		}
		versions, err := loadVersions(ctx, db, rows)
		if err != nil {
			return err
		}
		p.local.touch()
		if err := p.local.wait(ctx); err != nil {
			return err
		}
		cast, err := loadCast(ctx, db, rows)
		if err != nil {
			return err
		}
		page.Items = make([]providers.LibraryItem, 0, len(rows))
		for _, r := range rows {
			c := catalogItemOf(r, versions[r.ContentID], cast[r.ContentID])
			if it, ok := mapCatalogItem(&c, req.LibraryID); ok {
				page.Items = append(page.Items, it)
			}
		}
		if hasMore && len(rows) > 0 {
			page.Next = encodeLocalCursor(rows[len(rows)-1].ContentID)
		}
		return nil
	})
	return page, err
}

// localRecentlyAdded mirrors RecentlyAdded: movies and episodes first seen in
// a 30 day then a 365 day window, newest first.
func (p *Provider) localRecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	var out []providers.MediaItem
	err := p.local.use(ctx, "recent", recentSchema, func(db *sql.DB) error {
		var rows []catRow
		for i, w := range recentWindows {
			if i > 0 {
				if err := p.local.wait(ctx); err != nil {
					return err
				}
			}
			since := p.now().Add(-w).UTC()
			rs, err := db.QueryContext(ctx, recentSQL(), since, limit)
			if err != nil {
				return err
			}
			if rows, err = scanCatRows(rs); err != nil {
				return err
			}
			if len(rows) >= limit {
				break
			}
		}
		out = make([]providers.MediaItem, 0, len(rows))
		for _, r := range rows {
			c := catalogItemOf(r, nil, nil)
			out = append(out, mediaItemOf(c.catalogItem))
		}
		return nil
	})
	return out, err
}
