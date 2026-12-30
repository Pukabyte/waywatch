package jellyfin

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
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// ---------------------------------------------------------------- session control

// StopPlayback sends the Stop playstate command. Jellyfin forwards it to the
// client app over the client's own WebSocket; whether it obeys is up to the
// client (there is no server-side kill endpoint).
func (p *Provider) StopPlayback(ctx context.Context, sessionID string) error {
	if err := checkID("POST /Sessions/{id}/Playing/Stop", sessionID); err != nil {
		return err
	}
	return p.c.Do(ctx, http.MethodPost, "/Sessions/"+url.PathEscape(sessionID)+"/Playing/Stop", nil, nil, nil)
}

type messageCommand struct {
	Header    string `json:"Header,omitempty"`
	Text      string `json:"Text"`
	TimeoutMs *int64 `json:"TimeoutMs,omitempty"`
}

// SendMessage displays a message on the client (GeneralCommand DisplayMessage).
// An empty header becomes "Message from Server" on the server side.
func (p *Provider) SendMessage(ctx context.Context, sessionID, header, text string, timeout time.Duration) error {
	const op = "POST /Sessions/{id}/Message"
	if err := checkID(op, sessionID); err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("message text is required")}
	}
	body := messageCommand{Header: header, Text: text}
	if timeout > 0 {
		ms := timeout.Milliseconds()
		body.TimeoutMs = &ms
	}
	return p.c.Do(ctx, http.MethodPost, "/Sessions/"+url.PathEscape(sessionID)+"/Message", nil, body, nil)
}

// ---------------------------------------------------------------- users

type userDTO struct {
	ID               string `json:"Id"`
	Name             string `json:"Name"`
	LastLoginDate    jfTime `json:"LastLoginDate"`
	LastActivityDate jfTime `json:"LastActivityDate"`
	Policy           *struct {
		IsAdministrator bool `json:"IsAdministrator"`
		IsDisabled      bool `json:"IsDisabled"`
	} `json:"Policy"`
}

// Users lists all server accounts (GET /Users).
func (p *Provider) Users(ctx context.Context) ([]providers.User, error) {
	var raw []userDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Users", nil, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]providers.User, 0, len(raw))
	for _, u := range raw {
		if u.ID == "" {
			continue
		}
		pu := providers.User{
			ID:           u.ID,
			Name:         u.Name,
			LastActivity: u.LastActivityDate.Time,
			LastLogin:    u.LastLoginDate.Time,
		}
		if u.Policy != nil {
			pu.IsAdmin = u.Policy.IsAdministrator
			pu.IsDisabled = u.Policy.IsDisabled
		}
		out = append(out, pu)
	}
	return out, nil
}

// SetUserDisabled enables or disables an account. POST /Users/{id}/Policy
// replaces the whole policy, so this reads the current policy, flips only
// IsDisabled and posts every other field back unchanged (kept as raw JSON so
// fields this adapter does not know about survive). Administrators are
// refused before any write, matching the server's own rule. Disabling a user
// makes Jellyfin revoke that user's tokens, ending their sessions.
// Endpoint and server rules: Jellyfin OpenAPI UpdateUserPolicy and
// UserController.cs (docs/research/jellyfin-api.md section 8.2).
func (p *Provider) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	const op = "POST /Users/{id}/Policy"
	if err := checkID(op, userID); err != nil {
		return err
	}
	var u struct {
		Policy map[string]json.RawMessage `json:"Policy"`
	}
	if err := p.c.Do(ctx, http.MethodGet, "/Users/"+url.PathEscape(userID), nil, nil, &u); err != nil {
		return err
	}
	if u.Policy == nil {
		return protoErr("GET /Users/{id}", errors.New("user has no Policy"))
	}
	// The spec marks both provider ids as required; posting a policy without
	// them would be rejected or, worse, reset the user's auth provider.
	for _, k := range []string{"AuthenticationProviderId", "PasswordResetProviderId"} {
		if v, ok := u.Policy[k]; !ok || string(v) == "null" {
			return protoErr("GET /Users/{id}", errors.New("policy is missing "+k+"; refusing to replace it"))
		}
	}
	var isAdmin, isDisabled bool
	if v, ok := u.Policy["IsAdministrator"]; ok {
		if err := json.Unmarshal(v, &isAdmin); err != nil {
			return protoErr("GET /Users/{id}", err)
		}
	}
	if v, ok := u.Policy["IsDisabled"]; ok {
		if err := json.Unmarshal(v, &isDisabled); err != nil {
			return protoErr("GET /Users/{id}", err)
		}
	}
	if disabled && isAdmin {
		return &providers.Error{Kind: providers.ErrUnsupported, Op: op,
			Err:  errors.New("administrators cannot be disabled"),
			Hint: "Jellyfin does not allow disabling an administrator. Remove the administrator role in the Jellyfin dashboard first."}
	}
	if isDisabled == disabled {
		return nil // already in the requested state
	}
	u.Policy["IsDisabled"] = json.RawMessage(strconv.FormatBool(disabled))
	err := p.c.Do(ctx, http.MethodPost, "/Users/"+url.PathEscape(userID)+"/Policy", nil, u.Policy, nil)
	var pe *providers.Error
	if errors.As(err, &pe) && pe.StatusCode == http.StatusForbidden {
		// 403 here is a server rule, not bad credentials (the GET succeeded).
		cp := *pe
		cp.Kind = providers.ErrUnsupported
		cp.Hint = "Jellyfin refused the change. Administrators and the last enabled user cannot be disabled."
		return &cp
	}
	return err
}

// ---------------------------------------------------------------- devices

// deviceDTO deliberately has no AccessToken field: GET /Devices returns each
// device's live session token, and it must never be decoded, stored or logged.
type deviceDTO struct {
	ID               string `json:"Id"`
	Name             string `json:"Name"`
	CustomName       string `json:"CustomName"`
	AppName          string `json:"AppName"`
	AppVersion       string `json:"AppVersion"`
	LastUserID       string `json:"LastUserId"`
	LastUserName     string `json:"LastUserName"`
	DateLastActivity jfTime `json:"DateLastActivity"`
}

// Devices lists devices (GET /Devices). Access tokens are never exposed.
func (p *Provider) Devices(ctx context.Context) ([]providers.Device, error) {
	var res struct {
		Items []deviceDTO `json:"Items"`
	}
	if err := p.c.Do(ctx, http.MethodGet, "/Devices", nil, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.Device, 0, len(res.Items))
	for _, d := range res.Items {
		name := d.CustomName
		if name == "" {
			name = d.Name
		}
		out = append(out, providers.Device{
			ID:           d.ID,
			Name:         name,
			Client:       d.AppName,
			AppVersion:   d.AppVersion,
			LastUserID:   cleanGuid(d.LastUserID),
			LastUserName: d.LastUserName,
			LastActivity: d.DateLastActivity.Time,
		})
	}
	return out, nil
}

// ---------------------------------------------------------------- libraries

type virtualFolderDTO struct {
	Name           string `json:"Name"`
	CollectionType string `json:"CollectionType"`
	ItemID         string `json:"ItemId"`
}

// countTypes is what a library's item count counts, by CollectionType:
// playable items (episodes rather than series, tracks rather than albums).
var countTypes = map[string]string{
	"movies":      "Movie",
	"tvshows":     "Episode",
	"music":       "Audio",
	"musicvideos": "MusicVideo",
	"homevideos":  "Video,Photo",
	"books":       "Book,AudioBook",
	"boxsets":     "BoxSet",
	"":            "Movie,Episode,Audio,MusicVideo,Video,AudioBook,Book",
	"mixed":       "Movie,Episode,Audio,MusicVideo,Video,AudioBook,Book",
}

// libraryKind maps CollectionType to movies, tvshows, music, books, mixed or other.
func libraryKind(ct string) string {
	switch ct {
	case "movies", "tvshows", "music", "books", "mixed":
		return ct
	case "":
		return "mixed" // Jellyfin omits CollectionType for mixed libraries
	}
	return "other"
}

// Libraries lists libraries (GET /Library/VirtualFolders). Each count is one
// cheap GET /Items?parentId=...&limit=1 reading TotalRecordCount; a count that
// fails is left nil rather than failing the list.
func (p *Provider) Libraries(ctx context.Context) ([]providers.Library, error) {
	var raw []virtualFolderDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Library/VirtualFolders", nil, nil, &raw); err != nil {
		return nil, err
	}
	// Names, kinds and ids always come from the API (CollectionType is not a
	// database column); only the counts may come from the local database.
	var local map[string]*int64
	if p.local != nil {
		local, _ = localdb.Try(p.local.log, "jellyfin library counts",
			func() (map[string]*int64, error) { return p.localLibraryCounts(ctx, raw) },
			func() (map[string]*int64, error) { return nil, nil })
	}
	out := make([]providers.Library, 0, len(raw))
	for _, f := range raw {
		if f.ItemID == "" {
			continue // cannot be addressed
		}
		lib := providers.Library{ID: f.ItemID, Name: f.Name, Kind: libraryKind(f.CollectionType)}
		if types, ok := countTypes[f.CollectionType]; ok {
			if n, ok := local[f.ItemID]; ok {
				lib.ItemCount = n
			} else {
				lib.ItemCount = p.countItems(ctx, f.ItemID, types)
			}
		}
		out = append(out, lib)
	}
	return out, nil
}

func (p *Provider) countItems(ctx context.Context, parentID, types string) *int64 {
	q := url.Values{
		"parentId":               {parentID},
		"recursive":              {"true"},
		"includeItemTypes":       {types},
		"limit":                  {"1"},
		"enableTotalRecordCount": {"true"},
		"enableImages":           {"false"},
		"enableUserData":         {"false"},
	}
	var res struct {
		TotalRecordCount *int64 `json:"TotalRecordCount"`
	}
	if err := p.c.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil || res.TotalRecordCount == nil {
		return nil
	}
	n := *res.TotalRecordCount
	return &n
}

// ---------------------------------------------------------------- recently added

// RecentlyAdded returns the newest items by DateCreated. /Items/Latest needs a
// userId with an API key, so this uses /Items sorted by DateCreated. Tracks
// are excluded so one album does not flood the list.
func (p *Provider) RecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	q := url.Values{
		"recursive":              {"true"},
		"includeItemTypes":       {"Movie,Episode,MusicVideo,Video,AudioBook"},
		"sortBy":                 {"DateCreated,SortName"},
		"sortOrder":              {"Descending"},
		"fields":                 {"DateCreated"},
		"limit":                  {strconv.Itoa(limit)},
		"enableTotalRecordCount": {"false"},
		"enableUserData":         {"false"},
		"imageTypeLimit":         {"1"},
	}
	var res struct {
		Items []itemDTO `json:"Items"`
	}
	if err := p.c.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil {
		return nil, err
	}
	out := make([]providers.MediaItem, 0, len(res.Items))
	for i := range res.Items {
		if res.Items[i].ID == "" {
			continue
		}
		out = append(out, mapItem(&res.Items[i]))
	}
	return out, nil
}

// ---------------------------------------------------------------- images

// maxImageBytes bounds an image body streamed to the browser.
const maxImageBytes = 20 << 20

var imageTypes = map[string]string{"primary": "Primary", "backdrop": "Backdrop", "thumb": "Thumb", "logo": "Logo"}

// Image streams artwork from GET /Items/{id}/Images/{type}. For an episode,
// pass MediaItem.ImageItemID (the series) to get series artwork.
func (p *Provider) Image(ctx context.Context, itemID, kind string, maxWidth int) (io.ReadCloser, string, error) {
	const op = "GET /Items/{id}/Images/{type}"
	typ, ok := imageTypes[strings.ToLower(kind)]
	if !ok {
		return nil, "", &providers.Error{Kind: providers.ErrUnsupported, Op: op, Err: errors.New("unknown image kind " + strconv.Quote(kind))}
	}
	if err := checkID(op, itemID); err != nil {
		return nil, "", err
	}
	q := url.Values{"quality": {"90"}}
	if maxWidth > 0 {
		if maxWidth > 3840 {
			maxWidth = 3840
		}
		q.Set("maxWidth", strconv.Itoa(maxWidth))
	}
	resp, err := p.c.Raw(ctx, "/Items/"+url.PathEscape(itemID)+"/Images/"+typ, q)
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		resp.Body.Close()
		return nil, "", protoErr(op, errors.New("response is not an image ("+ct+")"))
	}
	return limitedBody{io.LimitReader(resp.Body, maxImageBytes), resp.Body}, ct, nil
}

type limitedBody struct {
	io.Reader
	io.Closer
}

// ---------------------------------------------------------------- scheduled tasks

type taskDTO struct {
	ID                        string   `json:"Id"`
	Name                      string   `json:"Name"`
	Description               string   `json:"Description"`
	Category                  string   `json:"Category"`
	State                     string   `json:"State"`
	CurrentProgressPercentage *float64 `json:"CurrentProgressPercentage"`
	LastExecutionResult       *struct {
		StartTimeUtc jfTime `json:"StartTimeUtc"`
		EndTimeUtc   jfTime `json:"EndTimeUtc"`
		Status       string `json:"Status"`
		ErrorMessage string `json:"ErrorMessage"`
	} `json:"LastExecutionResult"`
	Triggers []providers.MediaBrowserTrigger `json:"Triggers"`
}

// ScheduledTasks lists visible maintenance tasks (GET /ScheduledTasks).
func (p *Provider) ScheduledTasks(ctx context.Context) ([]providers.ScheduledTask, error) {
	var raw []taskDTO
	q := url.Values{"isHidden": {"false"}}
	if err := p.c.Do(ctx, http.MethodGet, "/ScheduledTasks", q, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]providers.ScheduledTask, 0, len(raw))
	for _, t := range raw {
		st := providers.ScheduledTask{
			ID:          t.ID,
			Name:        t.Name,
			Description: t.Description,
			Category:    t.Category,
			State:       strings.ToLower(t.State),
			Schedule:    providers.MediaBrowserSchedule(t.Triggers),
		}
		if st.State == "" {
			st.State = "idle"
		}
		if t.CurrentProgressPercentage != nil && st.State == "running" {
			v := *t.CurrentProgressPercentage
			st.Progress = &v
		}
		if r := t.LastExecutionResult; r != nil {
			st.LastStatus = strings.ToLower(r.Status)
			st.LastError = r.ErrorMessage
			st.LastStarted = r.StartTimeUtc.Time
			st.LastEnded = r.EndTimeUtc.Time
		}
		out = append(out, st)
	}
	return out, nil
}

// ---------------------------------------------------------------- activity log

type activityLogDTO struct {
	Items []struct {
		ID            int64  `json:"Id"`
		Name          string `json:"Name"`
		Overview      string `json:"Overview"`
		ShortOverview string `json:"ShortOverview"`
		Type          string `json:"Type"`
		Date          jfTime `json:"Date"`
		UserID        string `json:"UserId"`
		Severity      string `json:"Severity"`
	} `json:"Items"`
	TotalRecordCount int `json:"TotalRecordCount"`
}

// ActivityLog reads one page of the server's activity log, newest first
// (GET /System/ActivityLog/Entries).
func (p *Provider) ActivityLog(ctx context.Context, cursor string, limit int) (providers.ActivityLogPage, error) {
	offset, err := providers.OffsetCursor(cursor)
	if err != nil {
		return providers.ActivityLogPage{}, err
	}
	var res activityLogDTO
	q := url.Values{"startIndex": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
	if err := p.c.Do(ctx, http.MethodGet, "/System/ActivityLog/Entries", q, nil, &res); err != nil {
		return providers.ActivityLogPage{}, err
	}
	page := providers.ActivityLogPage{Next: providers.NextOffset(offset, len(res.Items), limit, res.TotalRecordCount)}
	for _, e := range res.Items {
		page.Entries = append(page.Entries, providers.ActivityEntry{
			ID:       strconv.FormatInt(e.ID, 10),
			Time:     e.Date.Time,
			Severity: providers.ActivitySeverity(e.Severity),
			Type:     e.Type,
			Title:    e.Name,
			Detail:   cmp.Or(e.ShortOverview, e.Overview),
			UserID:   cleanGuid(e.UserID),
		})
	}
	return page, nil
}
