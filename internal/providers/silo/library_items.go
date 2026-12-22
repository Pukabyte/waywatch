package silo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Per-item library listing (providers.LibraryItemLister) from
// GET /api/v2/admin/catalog/items (OpenAPI operation listAdminCatalogItems,
// admin:monitor:read). Query: limit (at most 200), cursor, library_id and
// include_people (only when getAdminCatalogCapabilities reports
// item_metadata). Each row is an AdminCatalogItem with versions
// (AdminCatalogItemVersion: container, codec_video, codec_audio, resolution,
// dynamic_range, bitrate_kbps, file_size). Sources: docs/research/silo-api.md
// section 3.6 and docs/research/library-items.md.
//
// Silo lists movies, series and episodes only, and reports no runtime.
// Episodes carry no genres or cast (their series does). Width is not
// reported; the height comes from the resolution label ("2160p").

type catalogVersion struct {
	LibraryID    string `json:"library_id"`
	Container    string `json:"container"`
	CodecVideo   string `json:"codec_video"`
	CodecAudio   string `json:"codec_audio"`
	Resolution   string `json:"resolution"`
	DynamicRange string `json:"dynamic_range"`
	BitrateKbps  int64  `json:"bitrate_kbps"`
	FileSize     int64  `json:"file_size"`
}

type castCredit struct {
	Name string `json:"name"`
}

type catalogFullItem struct {
	catalogItem
	SeriesID string           `json:"series_id"`
	Genres   []string         `json:"genres"`
	Cast     []castCredit     `json:"cast"`
	IMDbID   string           `json:"imdb_id"`
	TMDbID   string           `json:"tmdb_id"`
	TVDbID   string           `json:"tvdb_id"`
	Versions []catalogVersion `json:"versions"`
}

type catalogFullCollection struct {
	Items []catalogFullItem `json:"items"`
	Page  *pageInfo         `json:"page,omitempty"`
}

type catalogCapabilities struct {
	Allowed      bool `json:"allowed"`
	ItemListing  bool `json:"item_listing"`
	ItemMetadata bool `json:"item_metadata"`
}

// LibraryItems implements providers.LibraryItemLister. An empty LibraryID
// lists every enabled library (a key with only admin:monitor:read cannot
// list libraries); each item then carries its first library id.
func (p *Provider) LibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	if p.local != nil {
		after, isLocal, err := decodeLocalCursor(req.Cursor)
		switch {
		case err != nil:
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: "local library items", Err: err}
		case isLocal:
			// Silo's signed API cursors cannot continue a local scan, so a
			// failure here is reported and the caller restarts the listing
			// (the first page then uses the API while the database backs off).
			page, err := p.localLibraryItems(ctx, req, after, req.Limit)
			if err != nil {
				return providers.LibraryItemsPage{}, fmt.Errorf("local database read failed part way through the listing; restart it: %w", err)
			}
			return page, nil
		case req.Cursor == "":
			return localdb.Try(p.local.log, "silo-items",
				func() (providers.LibraryItemsPage, error) { return p.localLibraryItems(ctx, req, "", req.Limit) },
				func() (providers.LibraryItemsPage, error) { return p.apiLibraryItems(ctx, req) })
		}
	}
	return p.apiLibraryItems(ctx, req)
}

// SupportsChangedSince implements providers.IncrementalItemLister. Silo's
// catalog listing has no changed-since filter (only added_after, which misses
// edits), so only the PostgreSQL reader can filter, on updated_at
// (docs/research/silo-api.md, "Incremental listing"). Without it the listing
// ignores ChangedSince and returns every item, which is a superset.
func (p *Provider) SupportsChangedSince() bool { return p.local != nil }

func (p *Provider) apiLibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	const op = "GET /api/v2/admin/catalog/items"
	limit := req.Limit
	if limit <= 0 || limit > pageLimit {
		limit = pageLimit
	}
	people := false
	siloCursor := ""
	legacyCursor := false
	if req.Cursor == "" {
		var caps catalogCapabilities
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/capabilities", nil, nil, &caps); err == nil {
			people = caps.ItemMetadata
		}
	} else {
		v, err := url.ParseQuery(req.Cursor)
		if err != nil || (v.Get("p") != "0" && v.Get("p") != "1") || len(v.Get("c")) > 8192 {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unrecognized cursor")}
		}
		switch v.Get("v") {
		case "1":
			// Version 1 did not retain the page size. Prefer the current
			// effective limit so old cursors produced with a non-default
			// limit still work. If Silo rejects it below, retry its historic
			// default of 100 once and write a v2 cursor for the next page.
			legacyCursor = true
		case "2":
			storedLimit, parseErr := strconv.Atoi(v.Get("n"))
			if parseErr != nil || storedLimit < 1 || storedLimit > pageLimit {
				return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unrecognized cursor")}
			}
			limit = storedLimit
		default:
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unrecognized cursor")}
		}
		people, siloCursor = v.Get("p") == "1", v.Get("c")
	}
	var col catalogFullCollection
	fetch := func() error {
		q := pageQuery(limit, siloCursor)
		if req.LibraryID != "" {
			q.Set("library_id", req.LibraryID)
		}
		if people {
			q.Set("include_people", "true")
		}
		col = catalogFullCollection{}
		return p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/items", q, nil, &col)
	}
	if err := fetch(); err != nil && legacyCursor && limit != 100 && statusOf(err) == http.StatusBadRequest {
		// Silo signs the cursor against the complete query, including limit.
		// An old v1 cursor lacks that value; 100 was Waywatch's historical
		// library page default. Restrict this retry to a legacy cursor and 400
		// so normal API errors retain their original behavior.
		limit = 100
		err = fetch()
		if err != nil {
			return providers.LibraryItemsPage{}, forbidden(err, monitorNeed)
		}
	} else if err != nil {
		return providers.LibraryItemsPage{}, forbidden(err, monitorNeed)
	}
	page := providers.LibraryItemsPage{Items: make([]providers.LibraryItem, 0, len(col.Items))}
	for i := range col.Items {
		if it, ok := mapCatalogItem(&col.Items[i], req.LibraryID); ok {
			page.Items = append(page.Items, it)
		}
	}
	if col.Page != nil && col.Page.HasMore && col.Page.NextCursor != "" {
		pf := "0"
		if people {
			pf = "1"
		}
		// Retain the effective limit: Silo's opaque cursor is bound to it, and
		// library syncs may change their requested page size between pages.
		page.Next = url.Values{"v": {"2"}, "p": {pf}, "n": {strconv.Itoa(limit)}, "c": {col.Page.NextCursor}}.Encode()
	}
	return page, nil
}

func mapCatalogItem(c *catalogFullItem, libraryID string) (providers.LibraryItem, bool) {
	if c.ContentID == "" {
		return providers.LibraryItem{}, false
	}
	typ := mapItemType(c.Type)
	if strings.EqualFold(c.Type, "series") {
		typ = providers.ItemSeries
	}
	it := providers.LibraryItem{
		ID:            c.ContentID,
		Type:          typ,
		LibraryID:     libraryID,
		Title:         c.Title,
		Year:          c.Year,
		AddedAt:       c.AddedAt.UTC(),
		SeasonNumber:  c.SeasonNumber,
		EpisodeNumber: c.EpisodeNumber,
		ProviderIDs:   providers.ProviderIDs{IMDb: c.IMDbID, TMDb: c.TMDbID, TVDb: c.TVDbID},
	}
	if it.LibraryID == "" && len(c.LibraryIDs) > 0 {
		it.LibraryID = c.LibraryIDs[0]
	}
	if typ == providers.ItemEpisode {
		it.ParentID, it.ParentTitle = c.SeriesID, c.SeriesTitle
	}
	var size int64
	for i, v := range c.Versions {
		if i == 0 {
			it.Container = strings.ToLower(v.Container)
			it.VideoCodec = strings.ToLower(v.CodecVideo)
			it.Height = heightOf(v.Resolution)
			it.HDR = dynamicRange(v.DynamicRange)
			if v.BitrateKbps > 0 {
				it.Bitrate = v.BitrateKbps * 1000
			}
			if a := strings.ToLower(strings.TrimSpace(v.CodecAudio)); a != "" {
				it.AudioCodecs = []string{a}
			}
		}
		if v.FileSize > 0 {
			size += v.FileSize
		}
	}
	if size > 0 {
		it.SizeBytes = &size
	}
	for _, g := range c.Genres {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(it.Genres, g) && len(it.Genres) < 50 {
			it.Genres = append(it.Genres, g)
		}
	}
	for _, a := range c.Cast {
		if len(it.Actors) >= 20 {
			break
		}
		if n := strings.TrimSpace(a.Name); n != "" {
			it.Actors = append(it.Actors, n)
		}
	}
	return it, true
}

// dynamicRange maps AdminCatalogItemVersion.dynamic_range to the labels the
// other adapters use. Absent means the file was not probed.
func dynamicRange(s string) string {
	switch s {
	case "sdr":
		return "SDR"
	case "hdr10":
		return "HDR10"
	case "hdr10_plus":
		return "HDR10+"
	case "hlg":
		return "HLG"
	case "dolby_vision":
		return "DOVI"
	case "hdr_unknown":
		return "HDR"
	}
	return ""
}
