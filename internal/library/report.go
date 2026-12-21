package library

import (
	"context"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// AddedBetween returns the tracked items of a server added in [from, to),
// newest first, at most limit. ok is false when the server has no complete
// sync yet, so callers fall back to asking the server.
//
// An item's added time is the server's own date. Items without one count
// from when a sync first saw them, except those found by the first
// (baseline) sync, which are the library as it already was.
func (s *Service) AddedBetween(ctx context.Context, serverID int64, from, to time.Time, limit int) (items []providers.MediaItem, ok bool, err error) {
	st, err := s.state(ctx, serverID)
	if err != nil || st.BaselineAt == nil {
		return nil, false, err
	}
	f, t := from.UnixMilli(), to.UnixMilli()
	rows, err := s.db.R.QueryContext(ctx, `SELECT remote_id, item_type, title, parent_title, season_number, episode_number, year,
		COALESCE(runtime_ms,0), library_remote_id, parent_remote_id, COALESCE(added_at, first_seen_at) AS at FROM library_items
		WHERE server_id=? AND removed_at IS NULL AND item_type<>'series' AND (
			(added_at >= ? AND added_at < ?) OR (added_at IS NULL AND first_seen_at > ? AND first_seen_at >= ? AND first_seen_at < ?))
		ORDER BY at DESC, id DESC LIMIT ?`, serverID, f, t, *st.BaselineAt, f, t, limit)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items = []providers.MediaItem{}
	for rows.Next() {
		var it providers.MediaItem
		var typ string
		var season, episode, year *int
		var at int64
		var parent string
		if err := rows.Scan(&it.ID, &typ, &it.Title, &it.SeriesTitle, &season, &episode, &year, &it.DurationMS, &it.LibraryID, &parent, &at); err != nil {
			return nil, false, err
		}
		it.Type = providers.ItemType(typ)
		if it.Type == providers.ItemEpisode && parent != "" {
			it.ImageItemID = parent // the series' poster
		}
		it.SeasonNumber, it.EpisodeNumber, it.Year = season, episode, year
		it.AddedAt = time.UnixMilli(at).UTC()
		items = append(items, it)
	}
	return items, true, rows.Err()
}
