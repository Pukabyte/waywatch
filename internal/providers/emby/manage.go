package emby

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// StopPlayback implements providers.SessionController:
// POST /Sessions/{Id}/Playing/Stop. The spec declares a PlaystateRequest body
// while Emby's Kodi add-on sends none; {"Command":"Stop"} satisfies both.
func (p *Provider) StopPlayback(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: "stop playback", Err: errors.New("empty session id")}
	}
	path := "/Sessions/" + url.PathEscape(sessionID) + "/Playing/Stop"
	return p.client.Do(ctx, http.MethodPost, path, nil, map[string]string{"Command": "Stop"}, nil)
}

// SendMessage implements providers.SessionController:
// POST /Sessions/{Id}/Message with Header, Text and TimeoutMs as query
// parameters (Emby's spec; Jellyfin uses a JSON body instead). A zero timeout
// omits TimeoutMs, which makes the client ask the user to dismiss the message.
// Clients that do not list DisplayMessage in SupportedCommands may not show it
// (UNVERIFIED).
func (p *Provider) SendMessage(ctx context.Context, sessionID, header, text string, timeout time.Duration) error {
	if sessionID == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: "send message", Err: errors.New("empty session id")}
	}
	if header == "" { // Header is required by the spec
		header = p.cfg.ClientName
		if header == "" {
			header = "Waywatch"
		}
	}
	q := url.Values{"Header": {header}, "Text": {text}}
	if timeout > 0 {
		q.Set("TimeoutMs", strconv.FormatInt(timeout.Milliseconds(), 10))
	}
	return p.client.Do(ctx, http.MethodPost, "/Sessions/"+url.PathEscape(sessionID)+"/Message", q, nil, nil)
}

// Users implements providers.UserLister via the paged GET /Users/Query (the
// bare GET /Users is absent from every 4.x spec).
func (p *Provider) Users(ctx context.Context) ([]providers.User, error) {
	const page = 500
	var out []providers.User
	for start := 0; ; start += page {
		var res userQuery
		q := url.Values{"StartIndex": {strconv.Itoa(start)}, "Limit": {strconv.Itoa(page)}}
		if err := p.client.Do(ctx, http.MethodGet, "/Users/Query", q, nil, &res); err != nil {
			return nil, err
		}
		for _, u := range res.Items {
			usr := providers.User{ID: u.ID, Name: u.Name, LastActivity: u.LastActivityDate.Time, LastLogin: u.LastLoginDate.Time}
			if u.Policy != nil {
				usr.IsAdmin, usr.IsDisabled = u.Policy.IsAdministrator, u.Policy.IsDisabled
			}
			out = append(out, usr)
		}
		if len(res.Items) < page || (res.TotalRecordCount > 0 && len(out) >= res.TotalRecordCount) {
			return out, nil
		}
	}
}

// SetUserDisabled implements providers.UserManager. POST /Users/{Id}/Policy
// takes a full UserPolicy, and on Emby 4.10.3 a partial body resets every
// field it leaves out, so the current policy is read and posted back whole
// with only IsDisabled changed. Unknown policy fields are preserved byte for byte.
// Administrators are never disabled, and nothing is written when the account
// is already in the requested state. Endpoint: Emby REST API reference,
// UserService postUsersByIdPolicy (docs/research/emby-api.md).
func (p *Provider) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	const op = "set user disabled"
	if userID == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("empty user id")}
	}
	var u struct {
		Policy map[string]json.RawMessage `json:"Policy"`
	}
	path := "/Users/" + url.PathEscape(userID)
	if err := p.client.Do(ctx, http.MethodGet, path, nil, nil, &u); err != nil {
		return err
	}
	if len(u.Policy) == 0 {
		// Never post an empty policy: it could reset every permission.
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("server returned the user without a policy"),
			Hint: "The user's policy could not be read, so it was left unchanged."}
	}
	var isAdmin bool
	if raw, ok := u.Policy["IsAdministrator"]; ok {
		if err := json.Unmarshal(raw, &isAdmin); err != nil {
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unreadable IsAdministrator flag")}
		}
	}
	if isAdmin && disabled {
		return &providers.Error{Kind: providers.ErrUnsupported, Op: op,
			Hint: "Waywatch never disables administrator accounts. Remove administrator rights in Emby first if this is intended."}
	}
	var isDisabled bool
	if raw, ok := u.Policy["IsDisabled"]; ok {
		if err := json.Unmarshal(raw, &isDisabled); err != nil {
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unreadable IsDisabled flag")}
		}
	}
	if isDisabled == disabled {
		return nil // already in the requested state; nothing is written
	}
	u.Policy["IsDisabled"] = json.RawMessage(strconv.FormatBool(disabled))
	return p.client.Do(ctx, http.MethodPost, path+"/Policy", nil, u.Policy, nil)
}

// Devices implements providers.DeviceLister via GET /Devices (admin). Only
// identification fields are decoded, so no token can leak. The device ID is
// ReportedDeviceId (the client-reported ID; equal to the session DeviceId on
// Emby 4.10.3), falling back to Emby's own Id. Waywatch's
// own device is omitted.
func (p *Provider) Devices(ctx context.Context) ([]providers.Device, error) {
	var res deviceQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Devices", nil, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.Device, 0, len(res.Items))
	for _, d := range res.Items {
		id := d.ReportedDeviceID
		if id == "" {
			id = d.ID
		}
		if p.cfg.DeviceID != "" && id == p.cfg.DeviceID {
			continue
		}
		out = append(out, providers.Device{
			ID: id, Name: d.Name, Client: d.AppName, AppVersion: d.AppVersion,
			LastUserID: d.LastUserID, LastUserName: d.LastUserName, LastActivity: d.DateLastActivity.Time,
		})
	}
	return out, nil
}

// Libraries implements providers.LibraryLister via
// GET /Library/VirtualFolders/Query (the bare form is not in the 4.x specs).
// ItemCount is the number of non-folder items under the library from
// /Items?ParentId=..&Recursive=true&IsFolder=false&Limit=1 (ItemId as
// ParentId gave the right counts on Emby 4.10.3). A failed count leaves
// ItemCount nil rather than failing the listing.
func (p *Provider) Libraries(ctx context.Context) ([]providers.Library, error) {
	var res virtualFolderQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Library/VirtualFolders/Query", nil, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.Library, 0, len(res.Items))
	for _, f := range res.Items {
		id := f.ItemID
		if id == "" {
			id = f.ID
		}
		lib := providers.Library{ID: id, Name: f.Name, Kind: libraryKind(f.CollectionType)}
		if id != "" {
			lib.ItemCount = p.countItems(ctx, id)
		}
		out = append(out, lib)
	}
	return out, nil
}

func (p *Provider) countItems(ctx context.Context, parentID string) *int64 {
	var res itemQuery
	q := url.Values{
		"ParentId": {parentID}, "Recursive": {"true"}, "IsFolder": {"false"},
		"Limit": {"1"}, "EnableImages": {"false"}, "EnableUserData": {"false"},
	}
	if err := p.client.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil || res.TotalRecordCount == nil {
		return nil
	}
	n := *res.TotalRecordCount
	return &n
}

func libraryKind(collectionType string) string {
	switch lower(collectionType) {
	case "movies":
		return "movies"
	case "tvshows":
		return "tvshows"
	case "music":
		return "music"
	case "books", "audiobooks":
		return "books"
	case "", "mixed":
		return "mixed"
	}
	return "other"
}

// RecentlyAdded implements providers.RecentlyAddedLister via
// GET /Items sorted by DateCreated. /Users/{id}/Items/Latest needs a user
// context that an API key does not have. /Items without UserId worked with a
// dashboard API key on Emby 4.10.3; an error is returned as-is.
func (p *Provider) RecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 200)
	q := url.Values{
		"Recursive":        {"true"},
		"SortBy":           {"DateCreated"},
		"SortOrder":        {"Descending"},
		"IncludeItemTypes": {"Movie,Episode,Audio,AudioBook,MusicVideo,Video"},
		"Fields":           {"DateCreated,ParentId"},
		"IsFolder":         {"false"},
		"Limit":            {strconv.Itoa(limit)},
		"EnableUserData":   {"false"},
	}
	var res itemQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.MediaItem, 0, len(res.Items))
	for i := range res.Items {
		out = append(out, mapItem(&res.Items[i]))
	}
	return out, nil
}

// maxImageBytes bounds an image body streamed to the browser.
const maxImageBytes = 20 << 20

// Image implements providers.ImageFetcher via
// GET /Items/{Id}/Images/{Primary|Backdrop/0|Thumb|Logo}. Pass MediaItem.ImageItemID
// as itemID to get series art for episodes.
func (p *Provider) Image(ctx context.Context, itemID, kind string, maxWidth int) (io.ReadCloser, string, error) {
	var typ string
	switch kind {
	case "primary":
		typ = "Primary"
	case "backdrop":
		typ = "Backdrop/0"
	case "thumb":
		typ = "Thumb"
	case "logo":
		typ = "Logo"
	default:
		return nil, "", &providers.Error{Kind: providers.ErrUnsupported, Op: "image", Err: errors.New("unknown image kind " + strconv.Quote(kind))}
	}
	if itemID == "" {
		return nil, "", &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork."}
	}
	q := url.Values{"quality": {"90"}}
	if maxWidth > 0 {
		q.Set("maxWidth", strconv.Itoa(min(maxWidth, 3840)))
	}
	path := "/Items/" + url.PathEscape(itemID) + "/Images/" + typ
	resp, err := p.client.Raw(ctx, path, q)
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		resp.Body.Close()
		return nil, "", &providers.Error{Kind: providers.ErrProtocol, Op: "GET " + path, Err: errors.New("response is not an image")}
	}
	return limitedBody{Reader: io.LimitReader(resp.Body, maxImageBytes), Closer: resp.Body}, ct, nil
}

type limitedBody struct {
	io.Reader
	io.Closer
}

// ScheduledTasks implements providers.ScheduledTaskLister via
// GET /ScheduledTasks?IsHidden=false (admin).
func (p *Provider) ScheduledTasks(ctx context.Context) ([]providers.ScheduledTask, error) {
	var res []taskInfo
	if err := p.client.Do(ctx, http.MethodGet, "/ScheduledTasks", url.Values{"IsHidden": {"false"}}, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.ScheduledTask, 0, len(res))
	for _, t := range res {
		st := providers.ScheduledTask{ID: t.ID, Name: t.Name, Description: t.Description, Category: t.Category, State: lower(t.State),
			Schedule: providers.MediaBrowserSchedule(t.Triggers)}
		if st.State == "" {
			st.State = "idle"
		}
		if st.State == "running" && t.CurrentProgressPercentage != nil {
			v := *t.CurrentProgressPercentage
			st.Progress = &v
		}
		if r := t.LastExecutionResult; r != nil {
			st.LastStatus, st.LastError = lower(r.Status), r.ErrorMessage
			st.LastStarted, st.LastEnded = r.StartTimeUtc.Time, r.EndTimeUtc.Time
		}
		out = append(out, st)
	}
	return out, nil
}

// ActivityLog implements providers.ActivityLogReader via
// GET /System/ActivityLog/Entries (admin), which lists the newest entry first.
func (p *Provider) ActivityLog(ctx context.Context, cursor string, limit int) (providers.ActivityLogPage, error) {
	offset, err := providers.OffsetCursor(cursor)
	if err != nil {
		return providers.ActivityLogPage{}, err
	}
	var res activityLogQuery
	q := url.Values{"StartIndex": {strconv.Itoa(offset)}, "Limit": {strconv.Itoa(limit)}}
	if err := p.client.Do(ctx, http.MethodGet, "/System/ActivityLog/Entries", q, nil, &res); err != nil {
		return providers.ActivityLogPage{}, err
	}
	page := providers.ActivityLogPage{Next: providers.NextOffset(offset, len(res.Items), limit, res.TotalRecordCount)}
	for _, e := range res.Items {
		page.Entries = append(page.Entries, providers.ActivityEntry{ID: strconv.FormatInt(e.ID, 10), Time: e.Date.Time, Type: e.Type,
			Severity: providers.ActivitySeverity(e.Severity), Title: e.Name, Detail: cmp.Or(e.ShortOverview, e.Overview), UserID: e.UserID})
	}
	return page, nil
}
