package plex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// maxImageBytes bounds one proxied image.
const maxImageBytes = 10 << 20

// StopPlayback ends a session with POST /status/sessions/terminate. The
// reference documents 401 as "Server does not have the feature enabled", so
// a 401 here is reported as unsupported rather than as a bad token.
func (p *Provider) StopPlayback(ctx context.Context, sessionID string) error {
	const op = "POST /status/sessions/terminate"
	if strings.TrimSpace(sessionID) == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("empty session id")}
	}
	q := url.Values{"sessionId": {sessionID}, "reason": {"Playback was stopped by the server administrator."}}
	err := p.c.Do(ctx, http.MethodPost, "/status/sessions/terminate", q, nil, nil)
	switch statusOf(err) {
	case 0:
		return plexErr(err)
	case http.StatusUnauthorized:
		return &providers.Error{Kind: providers.ErrUnsupported, Op: op, StatusCode: http.StatusUnauthorized,
			Hint: "Plex answered that this server does not have the feature enabled. Stopping streams needs a server with the feature (Plex Pass is commonly required; unverified) and the owner's token."}
	case http.StatusNotFound:
		return &providers.Error{Kind: providers.ErrNotFound, Op: op, StatusCode: http.StatusNotFound, Hint: "The session has already ended."}
	}
	return plexErr(err)
}

// SendMessage is not offered: the Plex Media Server reference documents no
// endpoint for showing a message on a client.
func (p *Provider) SendMessage(context.Context, string, string, string, time.Duration) error {
	return providers.Unsupported("send message")
}

// leafTypes are the metadata type numbers counted per library type:
// playable items (episodes rather than shows, tracks rather than artists).
var leafTypes = map[string]string{"movie": "1", "show": "4", "artist": "10", "photo": "13"}

func libraryKind(t string) string {
	switch t {
	case "movie":
		return "movies"
	case "show":
		return "tvshows"
	case "artist":
		return "music"
	}
	return "other"
}

// apiLibraries lists library sections (GET /library/sections/all). Each count
// is GET /library/sections/{id}/all?type=<leaf type> with a page size of 0,
// which the reference documents as returning only the total size. A count
// that fails is left nil.
func (p *Provider) apiLibraries(ctx context.Context) ([]providers.Library, error) {
	var raw sectionsDTO
	if err := p.get(ctx, "/library/sections/all", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]providers.Library, 0, len(raw.MediaContainer.Directory))
	for _, d := range raw.MediaContainer.Directory {
		id := string(d.Key)
		if id == "" || strings.Contains(id, "/") {
			continue
		}
		lib := providers.Library{ID: id, Name: d.Title, Kind: libraryKind(d.Type)}
		if lt, ok := leafTypes[d.Type]; ok {
			lib.ItemCount = p.countItems(ctx, id, lt)
		}
		out = append(out, lib)
	}
	return out, nil
}

func (p *Provider) countItems(ctx context.Context, sectionID, typ string) *int64 {
	q := pageQuery(0, 0)
	q.Set("type", typ)
	var mc metadataContainer
	if err := p.get(ctx, "/library/sections/"+url.PathEscape(sectionID)+"/all", q, &mc); err != nil {
		return nil
	}
	if mc.MediaContainer.TotalSize == nil || *mc.MediaContainer.TotalSize < 0 {
		return nil
	}
	n := int64(*mc.MediaContainer.TotalSize)
	return &n
}

// apiRecentlyAdded reads the newest movies, episodes and tracks with the
// documented media query on GET /library/all (type=N&sort=addedAt:desc&
// limit=N) and merges them by addedAt.
func (p *Provider) apiRecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	var all []providers.MediaItem
	var firstErr error
	ok := 0
	for _, typ := range []string{"1", "4", "10"} {
		q := url.Values{"type": {typ}, "sort": {"addedAt:desc"}, "limit": {strconv.Itoa(limit)}}
		var mc metadataContainer
		if err := p.get(ctx, "/library/all", q, &mc); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok++
		for i := range mc.MediaContainer.Metadata {
			it := mapItem(&mc.MediaContainer.Metadata[i])
			if it.ID != "" {
				all = append(all, it)
			}
		}
	}
	if ok == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].AddedAt.After(all[j].AddedAt) })
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

var imageElements = map[string]string{"primary": "thumb", "thumb": "thumb", "backdrop": "art", "logo": "clearLogo"}

// Image fetches artwork. It reads the item (GET /library/metadata/{id}) for
// the element's server path, then asks the documented image transcoder
// (GET /photo/:/transcode) to scale it to maxWidth. If the transcoder
// refuses, the element is fetched directly (GET /library/metadata/{id}/
// {element}/{timestamp}). Only server-local /library/metadata/ paths are
// followed; artwork held at an external URL is not proxied.
func (p *Provider) Image(ctx context.Context, itemID, kind string, maxWidth int) (io.ReadCloser, string, error) {
	const op = "GET /library/metadata/{id}"
	elem, ok := imageElements[strings.ToLower(kind)]
	if !ok {
		return nil, "", &providers.Error{Kind: providers.ErrUnsupported, Op: op, Err: errors.New("unknown image kind " + strconv.Quote(kind))}
	}
	if itemID == "" || strings.ContainsAny(itemID, "/?#") {
		return nil, "", &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("invalid item id")}
	}
	var mc artworkContainer
	if err := p.get(ctx, "/library/metadata/"+url.PathEscape(itemID), nil, &mc); err != nil {
		return nil, "", err
	}
	if len(mc.MediaContainer.Metadata) == 0 {
		return nil, "", &providers.Error{Kind: providers.ErrNotFound, Op: op}
	}
	m := mc.MediaContainer.Metadata[0]
	path := m.Thumb
	switch elem {
	case "art":
		path = m.Art
	case "clearLogo":
		path = m.logo()
	}
	if !strings.HasPrefix(path, "/library/metadata/") || strings.Contains(path, "..") {
		return nil, "", &providers.Error{Kind: providers.ErrNotFound, Op: op, Hint: "The item has no artwork stored on the server."}
	}
	if maxWidth > 0 {
		if maxWidth > 3840 {
			maxWidth = 3840
		}
		q := url.Values{"url": {path}, "width": {strconv.Itoa(maxWidth)}, "height": {strconv.Itoa(maxWidth * 2)}, "upscale": {"0"}, "minSize": {"0"}}
		if elem == "clearLogo" {
			q.Set("format", "png") // keep the transparency
		}
		if rc, ct, err := p.fetchImage(ctx, "/photo/:/transcode", q); err == nil {
			return rc, ct, nil
		}
	}
	return p.fetchImage(ctx, path, nil)
}

// artworkContainer is the part of an item's metadata that names its artwork.
type artworkContainer struct {
	MediaContainer struct {
		Metadata []artworkDTO `json:"Metadata"`
	} `json:"MediaContainer"`
}

type artworkDTO struct {
	Thumb string `json:"thumb"`
	Art   string `json:"art"`
	// Read only for logos, so an unexpected shape never costs the poster.
	Image json.RawMessage `json:"Image"`
}

func (a artworkDTO) logo() string {
	var images []struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	_ = json.Unmarshal(a.Image, &images)
	for _, i := range images {
		if i.Type == "clearLogo" {
			return i.URL
		}
	}
	return ""
}

func (p *Provider) fetchImage(ctx context.Context, path string, q url.Values) (io.ReadCloser, string, error) {
	resp, err := p.c.Raw(ctx, path, q)
	if err != nil {
		return nil, "", plexErr(err)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		resp.Body.Close()
		return nil, "", &providers.Error{Kind: providers.ErrProtocol, Op: "GET " + path, Err: errors.New("response is not an image (" + ct + ")")}
	}
	return limitedBody{io.LimitReader(resp.Body, maxImageBytes), resp.Body}, ct, nil
}

type limitedBody struct {
	io.Reader
	io.Closer
}

// butlerDTO is the answer of GET /butler.
type butlerDTO struct {
	ButlerTasks struct {
		ButlerTask []struct {
			Name        string   `json:"name"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			Enabled     flexBool `json:"enabled"`
			Interval    flexInt  `json:"interval"` // days
		} `json:"ButlerTask"`
	} `json:"ButlerTasks"`
}

// activitiesDTO is the answer of GET /activities: what the server does now.
type activitiesDTO struct {
	MediaContainer struct {
		Activity []struct {
			UUID     string    `json:"uuid"`
			Title    string    `json:"title"`
			Subtitle string    `json:"subtitle"`
			Progress flexFloat `json:"progress"`
		} `json:"Activity"`
	} `json:"MediaContainer"`
}

// ScheduledTasks lists what the server is doing now (GET /activities),
// followed by its Butler maintenance tasks (GET /butler). Plex reports neither
// whether a Butler task is running nor when it last ran, so their state is
// left empty.
func (p *Provider) ScheduledTasks(ctx context.Context) ([]providers.ScheduledTask, error) {
	var butler butlerDTO
	if err := p.get(ctx, "/butler", nil, &butler); err != nil {
		return nil, err
	}
	var now activitiesDTO
	if err := p.get(ctx, "/activities", nil, &now); err != nil && statusOf(err) != http.StatusNotFound {
		return nil, err
	}
	var out []providers.ScheduledTask
	for _, a := range now.MediaContainer.Activity {
		st := providers.ScheduledTask{ID: "activity-" + a.UUID, Name: a.Title, Description: a.Subtitle, Category: "Running now", State: "running"}
		if v := float64(a.Progress); v >= 0 && v <= 100 { // -1: no known end
			st.Progress = &v
		}
		out = append(out, st)
	}
	for _, t := range butler.ButlerTasks.ButlerTask {
		st := providers.ScheduledTask{ID: t.Name, Name: t.Title, Description: t.Description, Category: "Maintenance", Schedule: "Turned off"}
		if st.Name == "" {
			st.Name = t.Name
		}
		if t.Enabled {
			st.Schedule = providers.DescribeSchedule([]providers.TaskTrigger{{Kind: "interval", Interval: time.Duration(t.Interval) * 24 * time.Hour}})
		}
		out = append(out, st)
	}
	return out, nil
}
