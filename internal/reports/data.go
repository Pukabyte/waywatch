package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// DataVersion is the version of the JSON report document.
const DataVersion = 1

// Data is a built report. Only the chosen sections are set. It is the JSON
// export and the input of every renderer.
type Data struct {
	Version      int                  `json:"version"`
	ReportID     int64                `json:"report_id,omitempty"`
	Name         string               `json:"name"`
	Title        string               `json:"title"`
	GeneratedAt  time.Time            `json:"generated_at"`
	Period       Period               `json:"period"`
	AllServers   bool                 `json:"all_servers"`
	Servers      []ServerRef          `json:"servers"`
	Sections     []Section            `json:"sections"`
	TopN         int                  `json:"top_n"`
	Branding     Branding             `json:"branding"`
	Summary      *Summary             `json:"summary,omitempty"`
	Trend        *Trend               `json:"trend,omitempty"`
	TopMovies    *TopList             `json:"top_movies,omitempty"`
	TopShows     *TopList             `json:"top_shows,omitempty"`
	TopUsers     *Ranking             `json:"top_users,omitempty"`
	TopClients   *Clients             `json:"top_clients,omitempty"`
	Quality      *Quality             `json:"playback_quality,omitempty"`
	Bandwidth    *Bandwidth           `json:"bandwidth,omitempty"`
	Availability *AvailabilitySection `json:"availability,omitempty"`
	Recent       *Recent              `json:"recently_added,omitempty"`

	// posters holds the artwork fetched for the Recently added section,
	// keyed by posterKey. It is not part of the JSON document.
	posters map[string]*poster
}

// ServerRef names a server in a report.
type ServerRef struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

// Summary is the activity summary.
type Summary struct {
	analytics.Summary
	PeakConcurrent int `json:"peak_concurrent"`
	// Previous is the same figures for the period before, for comparison.
	Previous *analytics.Summary `json:"previous"`
}

// Trend is plays and watch time per bucket.
type Trend struct {
	Bucket string            `json:"bucket"`
	Points []analytics.Point `json:"points"`
}

// TopList is a most-watched list.
type TopList struct {
	Items []TopEntry `json:"items"`
}

// TopEntry is one most-watched item.
type TopEntry struct {
	Title      string `json:"title"`
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Plays      int64  `json:"plays"`
	WatchedMS  int64  `json:"watched_ms"`
	Users      int64  `json:"users"`
}

// Ranking is a list of labels with plays and watch time.
type Ranking struct {
	Items []analytics.Item `json:"items"`
}

// Clients holds the client and device rankings.
type Clients struct {
	Clients []analytics.Item `json:"clients"`
	Devices []analytics.Item `json:"devices"`
}

// Quality is the playback quality breakdown.
type Quality struct {
	DirectPlay       int64            `json:"direct_play"`
	DirectStream     int64            `json:"direct_stream"`
	Transcode        int64            `json:"transcode"`
	Unknown          int64            `json:"unknown"`
	TranscodeReasons []analytics.Item `json:"transcode_reasons"`
	StreamResolution []analytics.Item `json:"stream_resolution"`
}

// Bandwidth is the estimated data delivered.
type Bandwidth struct {
	EstBytes  int64             `json:"est_bytes"`
	WatchedMS int64             `json:"watched_ms"`
	AvgMbps   *float64          `json:"avg_mbps"` // est_bytes over watch time; nil without watch time
	PerServer []ServerBandwidth `json:"per_server"`
	Estimated bool              `json:"estimated"` // always true: no figure here is measured
}

// ServerBandwidth is one server's estimated data delivered.
type ServerBandwidth struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Plays      int64  `json:"plays"`
	EstBytes   int64  `json:"est_bytes"`
}

// AvailabilitySection is server reachability from Waywatch's polls.
type AvailabilitySection struct {
	Servers []analytics.Availability `json:"servers"`
}

// Recent is the recently added media per server.
type Recent struct {
	Servers []RecentServer `json:"servers"`
}

// RecentServer is one server's recently added media.
type RecentServer struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Available  bool   `json:"available"`
	// Reason explains why the list is unavailable or incomplete.
	Reason string       `json:"reason,omitempty"`
	Movies []RecentItem `json:"movies"`
	Shows  []RecentShow `json:"shows"`
	Other  []RecentItem `json:"other"`
	Total  int          `json:"total"`
	// Counts of everything added in the period; the lists are capped.
	MovieCount   int  `json:"movie_count"`
	EpisodeCount int  `json:"episode_count"`
	SeriesCount  int  `json:"series_count"`
	OtherCount   int  `json:"other_count"`
	Partial      bool `json:"partial"` // the newest items checked were all in the period; more may exist
	// Tracked is true when the list comes from Waywatch's library item
	// tracking rather than the server's own recently added list.
	Tracked bool `json:"tracked"`
}

// RecentItem is one added item.
type RecentItem struct {
	Title   string    `json:"title"`
	Year    *int      `json:"year,omitempty"`
	Type    string    `json:"type"`
	AddedAt time.Time `json:"added_at"`
	// ImageID is the media server's id of the item whose artwork represents
	// it. It is only used to fetch posters and is not exported.
	ImageID string `json:"-"`
}

// RecentShow groups added episodes by series.
type RecentShow struct {
	SeriesTitle string   `json:"series_title"`
	Episodes    int      `json:"episodes"`
	Labels      []string `json:"labels"` // e.g. S02E03, at most 6
	ImageID     string   `json:"-"`      // the series' artwork on the media server
}

// ProviderSource returns live provider instances (the session tracker).
type ProviderSource interface {
	Provider(serverID int64) (providers.Provider, error)
}

// TrackedSource lists the items library tracking saw added to a server
// (*library.Service). ok is false while a server has no complete sync.
type TrackedSource interface {
	AddedBetween(ctx context.Context, serverID int64, from, to time.Time, limit int) (items []providers.MediaItem, ok bool, err error)
}

// builder collects report data.
type builder struct {
	an      *analytics.Service
	servers *servers.Store
	prov    ProviderSource
	tracked TrackedSource // nil = always ask the servers
	now     func() time.Time
}

// trackedLimit bounds the tracked additions read per server and period.
const trackedLimit = 5000

// recentFetchLimit is how many of the newest items are read per server.
const recentFetchLimit = 200

// maxRecentListed bounds the movies, shows and other items listed per server.
const maxRecentListed = 25

// effectiveScope combines the report's servers with the caller's scope
// (nil = unrestricted).
func effectiveScope(reportServers, callerScope []int64) []int64 {
	switch {
	case reportServers == nil && callerScope == nil:
		return nil
	case reportServers == nil:
		return slices.Clone(callerScope)
	case callerScope == nil:
		return slices.Clone(reportServers)
	}
	out := []int64{}
	for _, id := range reportServers {
		if slices.Contains(callerScope, id) {
			out = append(out, id)
		}
	}
	return out
}

// build collects the data for in over period p. scope is the caller's
// server scope (nil = every server).
func (b *builder) build(ctx context.Context, in *Input, p Period, scope []int64) (*Data, error) {
	loc, err := LoadZone(p.Timezone)
	if err != nil {
		return nil, invalid("%v", err)
	}
	ids := effectiveScope(in.ServerIDs, scope)
	all, err := b.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	d := &Data{Version: DataVersion, Name: in.Name, Title: in.title(), GeneratedAt: b.now().UTC(), Period: p,
		AllServers: in.ServerIDs == nil, Servers: []ServerRef{}, Sections: in.Sections, TopN: in.TopN, Branding: in.Branding}
	var list []*servers.Server
	for _, sv := range all {
		if ids == nil || slices.Contains(ids, sv.ID) {
			list = append(list, sv)
			d.Servers = append(d.Servers, ServerRef{ID: sv.ID, Name: sv.Name, Provider: string(sv.Provider)})
		}
	}
	f := analytics.Filter{From: p.From, To: p.To, ServerScope: ids, Loc: loc}
	names := map[int64]string{}
	for _, s := range d.Servers {
		names[s.ID] = s.Name
	}

	for _, sec := range in.Sections {
		var err error
		switch sec {
		case SecSummary:
			d.Summary, err = b.summary(ctx, f, p, loc)
		case SecTrend:
			bucket := trendBucket(p.Kind)
			var pts []analytics.Point
			if pts, err = b.an.Timeseries(ctx, f, bucket); err == nil {
				d.Trend = &Trend{Bucket: bucket, Points: pts}
			}
		case SecTopMovies:
			d.TopMovies, err = b.top(ctx, f, "movie", in.TopN, names)
		case SecTopShows:
			d.TopShows, err = b.top(ctx, f, "show", in.TopN, names)
		case SecTopUsers:
			var items []analytics.Item
			if items, err = b.an.Breakdown(ctx, f, "user", in.TopN); err == nil {
				d.TopUsers = &Ranking{Items: items}
			}
		case SecTopClients:
			c := &Clients{}
			if c.Clients, err = b.an.Breakdown(ctx, f, "client", in.TopN); err == nil {
				c.Devices, err = b.an.Breakdown(ctx, f, "device", in.TopN)
			}
			d.TopClients = c
		case SecQuality:
			d.Quality, err = b.quality(ctx, f, in.TopN)
		case SecBandwidth:
			d.Bandwidth, err = b.bandwidth(ctx, f, list)
		case SecAvailability:
			var av []analytics.Availability
			if av, err = b.an.Availability(ctx, f); err == nil {
				d.Availability = &AvailabilitySection{Servers: av}
			}
		case SecRecentlyAdded:
			d.Recent = b.recent(ctx, p, list)
			if in.Branding.ShowPosters {
				d.posters = b.fetchPosters(ctx, d.Recent)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("section %s: %w", sec, err)
		}
	}
	return d, nil
}

func (b *builder) summary(ctx context.Context, f analytics.Filter, p Period, loc *time.Location) (*Summary, error) {
	cur, err := b.an.Summary(ctx, f)
	if err != nil {
		return nil, err
	}
	prevP := p.previous(loc)
	pf := f
	pf.From, pf.To = prevP.From, prevP.To
	prev, err := b.an.Summary(ctx, pf)
	if err != nil {
		return nil, err
	}
	peak := 0
	pts, err := b.an.Concurrency(ctx, f, "day")
	if err != nil {
		return nil, err
	}
	for _, pt := range pts {
		peak = max(peak, pt.Peak)
	}
	return &Summary{Summary: *cur, PeakConcurrent: peak, Previous: prev}, nil
}

func (b *builder) top(ctx context.Context, f analytics.Filter, kind string, n int, names map[int64]string) (*TopList, error) {
	items, err := b.an.Top(ctx, f, kind, analytics.TopByPlays, n)
	if err != nil {
		return nil, err
	}
	out := &TopList{Items: []TopEntry{}}
	for _, it := range items {
		title := it.Title
		if kind == "show" {
			title = it.SeriesTitle
		}
		out.Items = append(out.Items, TopEntry{Title: title, ServerID: it.ServerID, ServerName: names[it.ServerID],
			Plays: it.Plays, WatchedMS: it.WatchedMS, Users: it.Users})
	}
	return out, nil
}

func (b *builder) quality(ctx context.Context, f analytics.Filter, n int) (*Quality, error) {
	sum, err := b.an.Summary(ctx, f)
	if err != nil {
		return nil, err
	}
	q := &Quality{DirectPlay: sum.DirectPlay, DirectStream: sum.DirectStream, Transcode: sum.Transcode, Unknown: sum.UnknownMethod}
	if q.TranscodeReasons, err = b.an.Breakdown(ctx, f, "transcode_reason", n); err != nil {
		return nil, err
	}
	if q.StreamResolution, err = b.an.Breakdown(ctx, f, "stream_resolution", n); err != nil {
		return nil, err
	}
	return q, nil
}

func (b *builder) bandwidth(ctx context.Context, f analytics.Filter, list []*servers.Server) (*Bandwidth, error) {
	total, err := b.an.Summary(ctx, f)
	if err != nil {
		return nil, err
	}
	bw := &Bandwidth{EstBytes: total.EstBytes, WatchedMS: total.WatchedMS, PerServer: []ServerBandwidth{}, Estimated: true}
	if total.WatchedMS > 0 && total.EstBytes > 0 {
		v := float64(total.EstBytes) * 8 / (float64(total.WatchedMS) / 1000) / 1e6
		bw.AvgMbps = &v
	}
	for _, sv := range list {
		sf := f
		sf.ServerID = sv.ID
		s, err := b.an.Summary(ctx, sf)
		if err != nil {
			return nil, err
		}
		if s.Plays == 0 {
			continue
		}
		bw.PerServer = append(bw.PerServer, ServerBandwidth{ServerID: sv.ID, ServerName: sv.Name, Plays: s.Plays, EstBytes: s.EstBytes})
	}
	sort.SliceStable(bw.PerServer, func(i, j int) bool { return bw.PerServer[i].EstBytes > bw.PerServer[j].EstBytes })
	return bw, nil
}

// recent lists the media added to each server in p: from library tracking
// when the server has a complete sync, otherwise from the server's newest
// items. Provider failures are reported per server; they never fail the
// report.
func (b *builder) recent(ctx context.Context, p Period, list []*servers.Server) *Recent {
	out := &Recent{Servers: []RecentServer{}}
	for _, sv := range list {
		rs := RecentServer{ServerID: sv.ID, ServerName: sv.Name, Movies: []RecentItem{}, Shows: []RecentShow{}, Other: []RecentItem{}}
		if b.tracked != nil {
			items, ok, err := b.tracked.AddedBetween(ctx, sv.ID, p.From, p.To, trackedLimit)
			if err == nil && ok {
				rs.Available, rs.Tracked = true, true
				fillRecent(&rs, items, p)
				rs.Partial = len(items) >= trackedLimit
				out.Servers = append(out.Servers, rs)
				continue
			}
		}
		items, reason := b.fetchRecent(ctx, sv)
		if reason != "" {
			rs.Reason = reason
			out.Servers = append(out.Servers, rs)
			continue
		}
		rs.Available = true
		fillRecent(&rs, items, p)
		out.Servers = append(out.Servers, rs)
	}
	return out
}

func (b *builder) fetchRecent(ctx context.Context, sv *servers.Server) ([]providers.MediaItem, string) {
	if !sv.Enabled {
		return nil, "The server is disabled in Waywatch."
	}
	if !sv.Capabilities.Has(providers.CapRecentlyAdded) {
		note := "This server does not offer a recently added list to Waywatch."
		if st, ok := sv.Capabilities[providers.CapRecentlyAdded]; ok && st.Note != "" {
			note += " " + st.Note
		}
		return nil, note
	}
	if b.prov == nil {
		return nil, "The server is not connected."
	}
	pv, err := b.prov.Provider(sv.ID)
	if err != nil {
		return nil, "The server is not connected."
	}
	rl, ok := pv.(providers.RecentlyAddedLister)
	if !ok {
		return nil, "This server's adapter cannot list recently added items."
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	items, err := rl.RecentlyAdded(cctx, recentFetchLimit)
	if err != nil {
		var pe *providers.Error
		if errors.As(err, &pe) && pe.Hint != "" {
			return nil, "The server did not return its recently added list: " + pe.Hint
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, "The server did not return its recently added list in time."
		}
		return nil, "The server did not return its recently added list."
	}
	return items, ""
}

// fillRecent keeps the items added within p and groups them.
func fillRecent(rs *RecentServer, items []providers.MediaItem, p Period) {
	shows := map[string]*RecentShow{}
	var order []string
	oldestInRange := len(items) > 0
	for _, it := range items {
		if it.AddedAt.IsZero() || it.AddedAt.Before(p.From) {
			oldestInRange = false
			continue
		}
		if !it.AddedAt.Before(p.To) {
			continue
		}
		rs.Total++
		switch it.Type {
		case providers.ItemMovie:
			rs.MovieCount++
			if len(rs.Movies) < maxRecentListed {
				rs.Movies = append(rs.Movies, RecentItem{Title: it.Title, Year: it.Year, Type: string(it.Type), AddedAt: it.AddedAt.UTC(), ImageID: imageID(it)})
			}
		case providers.ItemEpisode:
			rs.EpisodeCount++
			key := strings.TrimSpace(it.SeriesTitle)
			if key == "" {
				key = it.Title
			}
			sh, ok := shows[key]
			if !ok {
				sh = &RecentShow{SeriesTitle: key, Labels: []string{}, ImageID: imageID(it)}
				shows[key] = sh
				order = append(order, key)
			}
			sh.Episodes++
			if len(sh.Labels) < 6 {
				sh.Labels = append(sh.Labels, episodeLabel(it))
			}
		default:
			rs.OtherCount++
			if len(rs.Other) < maxRecentListed {
				rs.Other = append(rs.Other, RecentItem{Title: it.Title, Year: it.Year, Type: string(it.Type), AddedAt: it.AddedAt.UTC()})
			}
		}
	}
	rs.SeriesCount = len(order)
	for _, k := range order {
		if len(rs.Shows) >= maxRecentListed {
			break
		}
		sh := shows[k]
		sort.Strings(sh.Labels)
		rs.Shows = append(rs.Shows, *sh)
	}
	// Every item read was added on or after the period start: older
	// additions in the period may not have been read.
	rs.Partial = oldestInRange && len(items) >= recentFetchLimit
}

// imageID is the id Image() takes for it: the series for an episode when the
// source knows it, otherwise the item itself.
func imageID(it providers.MediaItem) string {
	if it.ImageItemID != "" {
		return it.ImageItemID
	}
	return it.ID
}

func episodeLabel(it providers.MediaItem) string {
	switch {
	case it.SeasonNumber != nil && it.EpisodeNumber != nil:
		return fmt.Sprintf("S%02dE%02d", *it.SeasonNumber, *it.EpisodeNumber)
	case it.EpisodeNumber != nil:
		return fmt.Sprintf("E%02d", *it.EpisodeNumber)
	}
	return it.Title
}
