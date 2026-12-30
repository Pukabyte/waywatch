package silo

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

const (
	monitorNeed  = "It requires the admin:monitor:read scope on an administrator's key"
	unscopedNeed = "It requires an unscoped administrator API key (admin:monitor:read does not cover it)"
)

// Users lists server accounts (GET /api/v2/admin/users). Silo accounts hold
// household profiles; Waywatch tracks the accounts, which is also what
// sessions name in user_id.
func (p *Provider) Users(ctx context.Context) ([]providers.User, error) {
	if p.local != nil {
		return localdb.Try(p.local.log, "silo-users",
			func() ([]providers.User, error) { return p.localUsers(ctx) },
			func() ([]providers.User, error) { return p.apiUsers(ctx) })
	}
	return p.apiUsers(ctx)
}

func (p *Provider) apiUsers(ctx context.Context) ([]providers.User, error) {
	var out []providers.User
	err := paginate(ctx, func(cursor string) (*pageInfo, error) {
		var col userCollection
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/users", pageQuery(pageLimit, cursor), nil, &col); err != nil {
			return nil, forbidden(err, monitorNeed)
		}
		for _, u := range col.Items {
			out = append(out, userOf(u))
		}
		return col.Page, nil
	})
	return out, err
}

// userOf maps an account, as the API returns it or as a local row builds it.
func userOf(u adminUser) providers.User {
	usr := providers.User{
		ID:         u.ID,
		Name:       u.Username,
		IsAdmin:    u.Role == "admin",
		IsDisabled: !u.Enabled,
	}
	if u.LastActiveAt != nil {
		usr.LastActivity = *u.LastActiveAt
	}
	return usr
}

// mediaItemOf maps a catalog row to a recently added item.
func mediaItemOf(it catalogItem) providers.MediaItem {
	mi := providers.MediaItem{
		ID:            it.ContentID,
		Type:          mapItemType(it.Type),
		Title:         it.Title,
		SeriesTitle:   it.SeriesTitle,
		SeasonNumber:  it.SeasonNumber,
		EpisodeNumber: it.EpisodeNumber,
		Year:          it.Year,
		ImageItemID:   it.ContentID,
		AddedAt:       it.AddedAt,
	}
	if len(it.LibraryIDs) > 0 {
		mi.LibraryID = it.LibraryIDs[0]
	}
	return mi
}

// Devices lists known devices (GET /api/v2/admin/devices). Silo reports the
// device platform, not the client application, so Client carries the
// platform and AppVersion stays empty.
func (p *Provider) Devices(ctx context.Context) ([]providers.Device, error) {
	var out []providers.Device
	err := paginate(ctx, func(cursor string) (*pageInfo, error) {
		var col deviceCollection
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/devices", pageQuery(pageLimit, cursor), nil, &col); err != nil {
			return nil, forbidden(err, monitorNeed)
		}
		for _, d := range col.Items {
			dev := providers.Device{
				ID:           d.DeviceID,
				Name:         display(firstNonEmpty(d.DeviceName, d.DevicePlatform, d.DeviceID)),
				Client:       display(d.DevicePlatform),
				LastUserID:   d.UserID,
				LastUserName: d.Username,
			}
			if d.LastUpdated != nil {
				dev.LastActivity = *d.LastUpdated
			}
			out = append(out, dev)
		}
		return col.Page, nil
	})
	return out, err
}

// Libraries lists libraries (GET /api/v2/libraries, unscoped admin key only).
// Silo's library list carries no item counts, so ItemCount is nil.
func (p *Provider) Libraries(ctx context.Context) ([]providers.Library, error) {
	if p.local != nil {
		return localdb.Try(p.local.log, "silo-libraries",
			func() ([]providers.Library, error) { return p.localLibraries(ctx) },
			func() ([]providers.Library, error) { return p.apiLibraries(ctx) })
	}
	return p.apiLibraries(ctx)
}

func (p *Provider) apiLibraries(ctx context.Context) ([]providers.Library, error) {
	var col libraryCollection
	if err := p.readClient(apiPrefix+"/libraries").Do(ctx, http.MethodGet, apiPrefix+"/libraries", nil, nil, &col); err != nil {
		return nil, forbidden(err, unscopedNeed)
	}
	out := make([]providers.Library, 0, len(col.Items))
	for _, l := range col.Items {
		out = append(out, providers.Library{ID: l.ID, Name: l.Name, Kind: libraryKind(l.Type)})
	}
	return out, nil
}

func libraryKind(t string) string {
	switch strings.ToLower(t) {
	case "movies":
		return "movies"
	case "series":
		return "tvshows"
	case "mixed":
		return "mixed"
	case "audiobooks", "ebooks", "manga", "comics":
		return "books"
	case "music":
		return "music"
	}
	return "other"
}

// recentWindows are the added_after look-back windows RecentlyAdded tries,
// widening until it has enough items.
var recentWindows = []time.Duration{30 * 24 * time.Hour, 365 * 24 * time.Hour}

// recentMaxPages bounds the catalog pages read per window.
const recentMaxPages = 10

// RecentlyAdded returns the newest movies and episodes
// (GET /api/v2/admin/catalog/items?added_after=..., admin:monitor:read).
// Silo lists the catalog in content_id order, so the adapter filters by a
// look-back window and sorts by added_at itself. Series rows are skipped
// because their episodes are listed individually.
func (p *Provider) RecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if p.local != nil {
		return localdb.Try(p.local.log, "silo-recent",
			func() ([]providers.MediaItem, error) { return p.localRecentlyAdded(ctx, limit) },
			func() ([]providers.MediaItem, error) { return p.apiRecentlyAdded(ctx, limit) })
	}
	return p.apiRecentlyAdded(ctx, limit)
}

func (p *Provider) apiRecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	var items []catalogItem
	for _, w := range recentWindows {
		items = items[:0]
		since := p.now().Add(-w).UTC().Format(time.RFC3339)
		cursor := ""
		for range recentMaxPages {
			q := pageQuery(pageLimit, cursor)
			q.Set("added_after", since)
			var col catalogCollection
			if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/items", q, nil, &col); err != nil {
				return nil, forbidden(err, monitorNeed)
			}
			for _, it := range col.Items {
				if strings.EqualFold(it.Type, "series") {
					continue
				}
				items = append(items, it)
			}
			if col.Page == nil || !col.Page.HasMore || col.Page.NextCursor == "" {
				break
			}
			cursor = col.Page.NextCursor
		}
		if len(items) >= limit {
			break
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].AddedAt.After(items[j].AddedAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]providers.MediaItem, 0, len(items))
	for _, it := range items {
		out = append(out, mediaItemOf(it))
	}
	return out, nil
}

// ScheduledTasks lists maintenance tasks (GET /api/v2/admin/tasks, unscoped
// admin key only). Silo's task state is per API process; with several API
// nodes this reports the node that answered.
func (p *Provider) ScheduledTasks(ctx context.Context) ([]providers.ScheduledTask, error) {
	var col taskCollection
	if err := p.readClient(apiPrefix+"/admin/tasks").Do(ctx, http.MethodGet, apiPrefix+"/admin/tasks", url.Values{}, nil, &col); err != nil {
		return nil, forbidden(err, unscopedNeed)
	}
	out := make([]providers.ScheduledTask, 0, len(col.Items))
	for _, t := range col.Items {
		st := providers.ScheduledTask{
			ID:          t.Key,
			Name:        t.Name,
			Description: t.Description,
			Category:    t.Category,
			State:       t.State,
			Schedule:    schedule(t.Triggers),
		}
		if t.NextRunAt != nil {
			st.NextRun = *t.NextRunAt
		}
		if t.State == "running" || t.State == "cancelling" {
			pr := t.Progress
			st.Progress = &pr
		}
		if t.LastExecution != nil {
			st.LastStatus = t.LastExecution.Status
			st.LastError = t.LastExecution.Error
			st.LastStarted = t.LastExecution.StartedAt
			st.LastEnded = t.LastExecution.CompletedAt
		}
		out = append(out, st)
	}
	return out, nil
}

func schedule(in []taskTrigger) string {
	out := make([]providers.TaskTrigger, 0, len(in))
	for _, t := range in {
		out = append(out, providers.TaskTrigger{Kind: t.Type, TimeOfDay: t.TimeOfDay,
			Day: time.Weekday(t.DayOfWeek).String(), Interval: time.Duration(t.IntervalMS) * time.Millisecond})
	}
	return providers.DescribeSchedule(out)
}

// ActivityLog reads one page of Silo's audit log, newest first
// (GET /api/v2/admin/logs/audit, unscoped admin key only).
func (p *Provider) ActivityLog(ctx context.Context, cursor string, limit int) (providers.ActivityLogPage, error) {
	var col auditCollection
	if err := p.readClient(apiPrefix+"/admin/logs/audit").Do(ctx, http.MethodGet, apiPrefix+"/admin/logs/audit", pageQuery(limit, cursor), nil, &col); err != nil {
		return providers.ActivityLogPage{}, forbidden(err, unscopedNeed)
	}
	var page providers.ActivityLogPage
	if col.Page != nil && col.Page.HasMore {
		page.Next = col.Page.NextCursor
	}
	for _, e := range col.Items {
		page.Entries = append(page.Entries, activityEntry(e))
	}
	return page, nil
}

func activityEntry(e auditEntry) providers.ActivityEntry {
	request := e.Method + " " + cmp.Or(e.PathPattern, e.Path)
	out := providers.ActivityEntry{ID: e.ID, Time: e.Timestamp, Severity: "info", Type: e.Action,
		Title: cmp.Or(e.Action, request), UserID: e.UserID, Address: e.ClientIP}
	switch {
	case e.StatusCode >= 500:
		out.Severity = "error"
	case e.StatusCode >= 400:
		out.Severity = "warning"
	}
	var parts []string
	if e.TargetType != "" {
		parts = append(parts, strings.TrimSpace(e.TargetType+" "+e.TargetID))
	}
	if len(e.Changes) > 0 {
		fields := make([]string, len(e.Changes))
		for i, c := range e.Changes {
			fields[i] = c.Field
		}
		parts = append(parts, "changed "+strings.Join(fields, ", "))
	}
	if e.Action != "" {
		parts = append(parts, request)
	}
	parts = append(parts, "HTTP "+strconv.Itoa(e.StatusCode))
	out.Detail = strings.Join(parts, " · ")
	return out
}
