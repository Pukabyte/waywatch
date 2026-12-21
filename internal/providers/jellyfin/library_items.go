package jellyfin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Per-item library listing (providers.LibraryItemLister).
//
// GET /Items with parentId, recursive=true, includeItemTypes, fields,
// startIndex and limit (Jellyfin OpenAPI, ItemsController GetItems; every
// parameter used here exists in the 10.10.7 and 12.4.0 specs). Sources and
// field types: docs/research/jellyfin-api.md section 9.4 and
// docs/research/library-items.md.

// listTypes is what a library's item listing contains, by CollectionType:
// playable items plus the series of episodes. Libraries without an entry
// (boxsets, playlists, live TV) are not listed: a box set library holds
// items that already belong to a movie library.
var listTypes = map[string]string{
	"movies":      "Movie",
	"tvshows":     "Series,Episode",
	"music":       "Audio",
	"musicvideos": "MusicVideo",
	"homevideos":  "Video",
	"books":       "AudioBook,Book",
	"":            "Movie,Series,Episode,Audio,MusicVideo,Video,AudioBook,Book",
	"mixed":       "Movie,Series,Episode,Audio,MusicVideo,Video,AudioBook,Book",
}

// libraryItemFields are the ItemFields requested. Path is deliberately not
// requested (a server filesystem path); MediaSources still carries one,
// which is never decoded.
const libraryItemFields = "DateCreated,Genres,MediaSources,MediaStreams,People,ProviderIds"

// maxListPage bounds the page size (research: keep pages at or below 500).
const maxListPage = 200

// maxActors bounds the cast kept per item.
const maxActors = 20

type libItemDTO struct {
	ID                string           `json:"Id"`
	Name              string           `json:"Name"`
	Type              string           `json:"Type"`
	SeriesName        string           `json:"SeriesName"`
	SeriesID          string           `json:"SeriesId"`
	Album             string           `json:"Album"`
	AlbumID           string           `json:"AlbumId"`
	ParentIndexNumber *int             `json:"ParentIndexNumber"`
	IndexNumber       *int             `json:"IndexNumber"`
	ProductionYear    *int             `json:"ProductionYear"`
	RunTimeTicks      *int64           `json:"RunTimeTicks"`
	Container         string           `json:"Container"`
	Width             *int             `json:"Width"`
	Height            *int             `json:"Height"`
	DateCreated       jfTime           `json:"DateCreated"`
	MediaStreams      []streamDTO      `json:"MediaStreams"`
	MediaSources      []mediaSourceDTO `json:"MediaSources"`
	Genres            []string         `json:"Genres"`
	People            []personDTO      `json:"People"`
	ProviderIDs       map[string]any   `json:"ProviderIds"`
	LocationType      string           `json:"LocationType"`
}

// mediaSourceDTO is the subset of MediaSourceInfo read here. Path is not
// decoded.
type mediaSourceDTO struct {
	Container    string      `json:"Container"`
	Size         *int64      `json:"Size"`
	Bitrate      *int64      `json:"Bitrate"`
	RunTimeTicks *int64      `json:"RunTimeTicks"`
	MediaStreams []streamDTO `json:"MediaStreams"`
}

type personDTO struct {
	Name string `json:"Name"`
	Type string `json:"Type"`
}

type itemPageDTO struct {
	Items            []libItemDTO `json:"Items"`
	TotalRecordCount *int64       `json:"TotalRecordCount"`
}

// listCursor is the state carried between pages: the offset and the item
// types (resolved from the library's CollectionType on the first page).
type listCursor struct {
	offset int
	types  string
}

func (c listCursor) encode() string {
	return url.Values{"v": {"1"}, "o": {strconv.Itoa(c.offset)}, "t": {c.types}}.Encode()
}

func decodeCursor(s string) (listCursor, error) {
	v, err := url.ParseQuery(s)
	if err != nil || v.Get("v") != "1" {
		return listCursor{}, errors.New("unrecognized cursor")
	}
	o, err := strconv.Atoi(v.Get("o"))
	if err != nil || o < 0 {
		return listCursor{}, errors.New("unrecognized cursor")
	}
	t := v.Get("t")
	if !validTypeList(t) {
		return listCursor{}, errors.New("unrecognized cursor")
	}
	return listCursor{offset: o, types: t}, nil
}

// validTypeList accepts only type lists this adapter produces.
func validTypeList(t string) bool {
	for _, v := range listTypes {
		if v == t {
			return true
		}
	}
	return false
}

// LibraryItems implements providers.LibraryItemLister.
func (p *Provider) LibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	const op = "GET /Items"
	if req.LibraryID == "" {
		return providers.LibraryItemsPage{}, providers.Unsupported(op + " (all libraries)")
	}
	if err := checkID(op, req.LibraryID); err != nil {
		return providers.LibraryItemsPage{}, err
	}
	limit := req.Limit
	if limit <= 0 || limit > maxListPage {
		limit = maxListPage
	}
	var cur listCursor
	if req.Cursor == "" {
		types, ok, err := p.libraryListTypes(ctx, req.LibraryID)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		if !ok {
			return providers.LibraryItemsPage{Items: []providers.LibraryItem{}}, nil // not a media library
		}
		cur = listCursor{types: types}
	} else {
		c, err := decodeCursor(req.Cursor)
		if err != nil {
			return providers.LibraryItemsPage{}, protoErr(op, err)
		}
		cur = c
	}
	if p.local == nil || !localListable(cur.types) {
		return p.apiLibraryItems(ctx, req.LibraryID, cur, limit, req.ChangedSince)
	}
	return localdb.Try(p.local.log, "jellyfin library items",
		func() (providers.LibraryItemsPage, error) {
			return p.localLibraryItems(ctx, req.LibraryID, cur, limit, req.ChangedSince)
		},
		func() (providers.LibraryItemsPage, error) {
			return p.apiLibraryItems(ctx, req.LibraryID, cur, limit, req.ChangedSince)
		})
}

// SupportsChangedSince implements providers.IncrementalItemLister. The API
// path filters with minDateLastSaved and the local path with
// BaseItems.DateLastSaved (docs/research/jellyfin-api.md, "Incremental
// listing").
func (p *Provider) SupportsChangedSince() bool { return true }

// changedSinceParams adds the change-time filter. Both names are sent: Jellyfin
// 10.8 to 10.10 compile minDateLastSaved to a clause bound to the
// minDateLastSavedForUser parameter, so it alone matches nothing there; every
// version treats the two the same way once both are set.
func changedSinceParams(q url.Values, since time.Time) {
	if since.IsZero() {
		return
	}
	v := since.UTC().Format("2006-01-02T15:04:05.0000000Z")
	q.Set("minDateLastSaved", v)
	q.Set("minDateLastSavedForUser", v)
}

// apiLibraryItems lists one page through GET /Items.
func (p *Provider) apiLibraryItems(ctx context.Context, libraryID string, cur listCursor, limit int, since time.Time) (providers.LibraryItemsPage, error) {
	q := url.Values{
		"parentId":               {libraryID},
		"recursive":              {"true"},
		"includeItemTypes":       {cur.types},
		"excludeLocationTypes":   {"Virtual"},
		"fields":                 {libraryItemFields},
		"sortBy":                 {"DateCreated,SortName"},
		"sortOrder":              {"Ascending"},
		"startIndex":             {strconv.Itoa(cur.offset)},
		"limit":                  {strconv.Itoa(limit)},
		"enableTotalRecordCount": {strconv.FormatBool(cur.offset == 0)},
		"enableImages":           {"false"},
		"enableUserData":         {"false"},
	}
	changedSinceParams(q, since)
	var res itemPageDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil {
		return providers.LibraryItemsPage{}, err
	}
	page := providers.LibraryItemsPage{Items: make([]providers.LibraryItem, 0, len(res.Items))}
	if cur.offset == 0 {
		// Only the first page asks for the total. With
		// enableTotalRecordCount=false, Jellyfin 12.4 reports the number of
		// items on the page instead (10.11 still reports the full count).
		page.Total = res.TotalRecordCount
	}
	for i := range res.Items {
		if it, ok := mapLibraryItem(&res.Items[i]); ok {
			page.Items = append(page.Items, it)
		}
	}
	// A full page means there may be more; a short page is the last one.
	if len(res.Items) >= limit {
		page.Next = listCursor{offset: cur.offset + len(res.Items), types: cur.types}.encode()
	}
	return page, nil
}

// libraryListTypes resolves the item types to list for a library from its
// CollectionType (GET /Library/VirtualFolders). ok is false when the library
// is not one Waywatch lists items of.
func (p *Provider) libraryListTypes(ctx context.Context, libraryID string) (string, bool, error) {
	var raw []virtualFolderDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Library/VirtualFolders", nil, nil, &raw); err != nil {
		return "", false, err
	}
	for _, f := range raw {
		if f.ItemID != libraryID {
			continue
		}
		t, ok := listTypes[f.CollectionType]
		return t, ok, nil
	}
	return "", false, &providers.Error{Kind: providers.ErrNotFound, Op: "GET /Library/VirtualFolders",
		Err: errors.New("library not found"), Hint: "The library no longer exists on the server."}
}

func mapLibraryItemType(t string) providers.ItemType {
	if t == "Series" {
		return providers.ItemSeries
	}
	return mapItemType(t)
}

// mapLibraryItem maps one BaseItemDto. Codec, resolution and dynamic range
// come from the first media source (the default version) and its default
// video stream; the size is the sum of every version's reported size.
func mapLibraryItem(d *libItemDTO) (providers.LibraryItem, bool) {
	if d.ID == "" || d.LocationType == "Virtual" {
		return providers.LibraryItem{}, false // virtual items (missing episodes) have no media
	}
	it := providers.LibraryItem{
		ID:          d.ID,
		Type:        mapLibraryItemType(d.Type),
		Title:       d.Name,
		AddedAt:     d.DateCreated.Time,
		Container:   containerName(d.Container, ""),
		Genres:      cleanStrings(d.Genres, 50),
		ProviderIDs: providerIDs(d.ProviderIDs),
	}
	if d.ProductionYear != nil && *d.ProductionYear > 0 {
		y := *d.ProductionYear
		it.Year = &y
	}
	switch d.Type {
	case "Episode":
		it.ParentID, it.ParentTitle = cleanGuid(d.SeriesID), d.SeriesName
		it.SeasonNumber, it.EpisodeNumber = d.ParentIndexNumber, d.IndexNumber
	case "Audio":
		it.ParentID, it.ParentTitle = cleanGuid(d.AlbumID), d.Album
	}
	if d.RunTimeTicks != nil && *d.RunTimeTicks > 0 {
		it.RuntimeMS = ticksToMS(*d.RunTimeTicks)
	}
	streams := d.MediaStreams
	if len(d.MediaSources) > 0 {
		src := d.MediaSources[0]
		if len(src.MediaStreams) > 0 {
			streams = src.MediaStreams
		}
		// Prefer the source's container: for an MP4, Jellyfin 12.4 reports
		// the item's Container as ffprobe's list "mov,mp4,m4a,3gp,3g2,mj2"
		// while the media source says "mp4".
		if src.Container != "" {
			it.Container = src.Container
		}
		if src.Bitrate != nil && *src.Bitrate > 0 {
			it.Bitrate = *src.Bitrate
		}
		if it.RuntimeMS == 0 && src.RunTimeTicks != nil && *src.RunTimeTicks > 0 {
			it.RuntimeMS = ticksToMS(*src.RunTimeTicks)
		}
		var total int64
		known := false
		for _, ms := range d.MediaSources {
			if ms.Size != nil && *ms.Size > 0 {
				total += *ms.Size
				known = true
			}
		}
		if known {
			it.SizeBytes = &total
		}
	}
	var video *streamDTO
	for i := range streams {
		s := &streams[i]
		switch s.Type {
		case "Video":
			if video == nil || (s.IsDefault && !video.IsDefault) {
				video = s
			}
		case "Audio":
			if c := strings.ToLower(strings.TrimSpace(s.Codec)); c != "" && !slices.Contains(it.AudioCodecs, c) {
				it.AudioCodecs = append(it.AudioCodecs, c)
			}
		}
	}
	if video != nil {
		it.VideoCodec = strings.ToLower(video.Codec)
		if video.Width != nil {
			it.Width = *video.Width
		}
		if video.Height != nil {
			it.Height = *video.Height
		}
		it.HDR = hdrLabel(video)
	}
	if it.Width == 0 && it.Height == 0 && video != nil {
		if d.Width != nil {
			it.Width = *d.Width
		}
		if d.Height != nil {
			it.Height = *d.Height
		}
	}
	for _, pe := range d.People {
		if len(it.Actors) >= maxActors {
			break
		}
		if pe.Type == "Actor" && strings.TrimSpace(pe.Name) != "" {
			it.Actors = append(it.Actors, strings.TrimSpace(pe.Name))
		}
	}
	return it, true
}

// providerIDs reads Imdb, Tmdb and Tvdb from ProviderIds. Keys are matched
// case-insensitively because servers and plugins differ in casing.
func providerIDs(m map[string]any) providers.ProviderIDs {
	var out providers.ProviderIDs
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || len(s) > 64 {
			continue
		}
		switch strings.ToLower(k) {
		case "imdb":
			out.IMDb = s
		case "tmdb":
			out.TMDb = s
		case "tvdb":
			out.TVDb = s
		}
	}
	return out
}

// cleanStrings trims, drops empty values and duplicates, and caps the list.
func cleanStrings(in []string, maxN int) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) >= maxN {
			break
		}
	}
	return out
}
