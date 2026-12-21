package library

import (
	"context"
	"fmt"
	"strings"
)

// MaxDigestItems bounds the items listed in one digest; Count still counts
// every addition.
const MaxDigestItems = 25

// AddedDigest is the payload of events.TopicLibraryAdded: the items one sync
// pass found that were not in the server's libraries before. One digest is
// published per pass, however many items it found, so a large import yields
// one notification.
type AddedDigest struct {
	ServerID    int64       `json:"server_id"`
	ServerName  string      `json:"server_name"`
	Generation  int64       `json:"generation"`            // the pass that found the items (a quick pass: its start time in ms)
	Incremental bool        `json:"incremental,omitempty"` // found by a quick pass
	Count       int64       `json:"count"`                 // every addition of the pass
	Movies      int64       `json:"movies"`
	Episodes    int64       `json:"episodes"`
	Series      int64       `json:"series"` // distinct series of the added episodes
	Other       int64       `json:"other"`
	Items       []AddedItem `json:"items"` // the first MaxDigestItems, oldest addition first
}

// AddedItem is one addition in a digest.
type AddedItem struct {
	Type          string `json:"type"`
	Title         string `json:"title"`
	SeriesTitle   string `json:"series_title,omitempty"`
	SeasonNumber  *int64 `json:"season_number,omitempty"`
	EpisodeNumber *int64 `json:"episode_number,omitempty"`
	Year          *int64 `json:"year,omitempty"`
}

// Label renders an item for a message: "Series S01E02 - Title", "Title (2019)".
func (a AddedItem) Label() string {
	switch {
	case a.Type == "episode" && a.SeasonNumber != nil && a.EpisodeNumber != nil:
		return fmt.Sprintf("%s S%02dE%02d - %s", a.SeriesTitle, *a.SeasonNumber, *a.EpisodeNumber, a.Title)
	case a.Type == "episode" && a.SeriesTitle != "":
		return a.SeriesTitle + " - " + a.Title
	case a.Year != nil:
		return withYear(a.Title, *a.Year)
	}
	return a.Title
}

// withYear appends " (year)" unless the title already ends with it: without
// online metadata, Jellyfin 12.4 titles a movie after its folder, for
// example "Late Arrival (2025)", and still reports the year.
func withYear(title string, year int64) string {
	suffix := fmt.Sprintf("(%d)", year)
	if strings.HasSuffix(strings.TrimSpace(title), suffix) {
		return title
	}
	return title + " " + suffix
}

// fillDigest reads the additions recorded since the pass started. Series
// rows are counted as additions of the library but not listed when the
// series' episodes are.
func (s *Service) fillDigest(ctx context.Context, d *AddedDigest, serverID, since int64) error {
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(item_type='movie'),0), COALESCE(SUM(item_type='episode'),0),
		COUNT(DISTINCT CASE WHEN item_type='episode' THEN parent_title END), COALESCE(SUM(item_type NOT IN ('movie','episode','series')),0)
		FROM library_item_events WHERE server_id=? AND kind='added' AND ts>=? AND item_type<>'series'`, serverID, since).
		Scan(&d.Count, &d.Movies, &d.Episodes, &d.Series, &d.Other)
	if err != nil {
		return err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT item_type,title,parent_title,season_number,episode_number,year FROM library_item_events
		WHERE server_id=? AND kind='added' AND ts>=? AND item_type<>'series' ORDER BY id LIMIT ?`, serverID, since, MaxDigestItems)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a AddedItem
		if err := rows.Scan(&a.Type, &a.Title, &a.SeriesTitle, &a.SeasonNumber, &a.EpisodeNumber, &a.Year); err != nil {
			return err
		}
		d.Items = append(d.Items, a)
	}
	return rows.Err()
}
