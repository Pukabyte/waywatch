package silo

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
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
	const op = "GET /api/v2/admin/catalog/items"
	limit := req.Limit
	if limit <= 0 || limit > pageLimit {
		limit = pageLimit
	}
	people := false
	siloCursor := ""
	if req.Cursor == "" {
		var caps catalogCapabilities
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/capabilities", nil, nil, &caps); err == nil {
			people = caps.ItemMetadata
		}
	} else {
		v, err := url.ParseQuery(req.Cursor)
		if err != nil || v.Get("v") != "1" || (v.Get("p") != "0" && v.Get("p") != "1") || len(v.Get("c")) > 8192 {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("unrecognized cursor")}
		}
		people, siloCursor = v.Get("p") == "1", v.Get("c")
	}
	q := pageQuery(limit, siloCursor)
	if req.LibraryID != "" {
		q.Set("library_id", req.LibraryID)
	}
	if people {
		q.Set("include_people", "true")
	}
	var col catalogFullCollection
	if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/items", q, nil, &col); err != nil {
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
		page.Next = url.Values{"v": {"1"}, "p": {pf}, "c": {col.Page.NextCursor}}.Encode()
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
