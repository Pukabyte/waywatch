package emby

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Per-item library listing (providers.LibraryItemLister).
//
// GET /emby/Items with ParentId, Recursive, IncludeItemTypes, Fields, SortBy,
// SortOrder, StartIndex and Limit; the response is QueryResult_BaseItemDto
// ({Items, TotalRecordCount}). Every parameter is in the Emby 4.10.2.0
// OpenAPI document (MediaBrowser/Emby.SDK, Resources/OpenApi/openapi_v3.json).
// Sources and open questions: docs/research/emby-api.md section 9 and
// docs/research/library-items.md.
//
// Checked against Emby 4.10.3.0 (docs/research/live-verification.md): the
// library ItemId works as ParentId, /Items answers a dashboard API key
// without a UserId, and MediaSources (not in the documented Fields list) is
// returned alongside the top-level Size and Bitrate. The adapter reads
// either and leaves the size unknown when neither is present.

// embyListTypes is what a library listing contains, by CollectionType
// (lower case). Libraries without an entry (boxsets, playlists, live TV)
// are not listed.
var embyListTypes = map[string]string{
	"movies":      "Movie",
	"tvshows":     "Series,Episode",
	"music":       "Audio",
	"musicvideos": "MusicVideo",
	"homevideos":  "Video",
	"books":       "AudioBook,Book",
	"audiobooks":  "AudioBook,Book",
	"":            "Movie,Series,Episode,Audio,MusicVideo,Video,AudioBook,Book",
	"mixed":       "Movie,Series,Episode,Audio,MusicVideo,Video,AudioBook,Book",
}

const (
	embyItemFields = "DateCreated,ProductionYear,Genres,MediaSources,MediaStreams,People,ProviderIds"
	embyMaxPage    = 200
	embyMaxActors  = 20
	// A page can be expensive when MediaSources and MediaStreams are included.
	// Retrying with successively smaller pages keeps one slow response from
	// abandoning the complete library pass.
	embyMinRetryPage = 25
	embyPageAttempts = 2
	embyRetryReserve = 20 * time.Second
)

// embyID accepts Emby item ids (numeric or hex) and rejects anything that
// could alter the request.
var embyID = regexp.MustCompile(`^[0-9A-Za-z-]{1,128}$`)

type libItem struct {
	// Native enum values unknown to this reader require canonical API metadata.
	localNeedsAPI bool
	// The server does not list this database row, so neither does the reader.
	localOmit bool

	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	Type              string            `json:"Type"`
	SeriesName        string            `json:"SeriesName"`
	SeriesID          string            `json:"SeriesId"`
	Album             string            `json:"Album"`
	AlbumID           string            `json:"AlbumId"`
	IndexNumber       *int              `json:"IndexNumber"`
	ParentIndexNumber *int              `json:"ParentIndexNumber"`
	ProductionYear    *int              `json:"ProductionYear"`
	RunTimeTicks      int64             `json:"RunTimeTicks"`
	Container         string            `json:"Container"`
	Size              *int64            `json:"Size"`
	Bitrate           int64             `json:"Bitrate"`
	Width             int               `json:"Width"`
	Height            int               `json:"Height"`
	LocationType      string            `json:"LocationType"`
	DateCreated       embyTime          `json:"DateCreated"`
	MediaStreams      []mediaStream     `json:"MediaStreams"`
	MediaSources      []libMediaSource  `json:"MediaSources"`
	Genres            []string          `json:"Genres"`
	People            []libPerson       `json:"People"`
	ProviderIDs       map[string]string `json:"ProviderIds"`
}

// libMediaSource is the subset of MediaSourceInfo read here; Path is never
// decoded.
type libMediaSource struct {
	Container    string        `json:"Container"`
	Size         *int64        `json:"Size"`
	Bitrate      int64         `json:"Bitrate"`
	RunTimeTicks int64         `json:"RunTimeTicks"`
	MediaStreams []mediaStream `json:"MediaStreams"`
}

type libPerson struct {
	Name string `json:"Name"`
	Type string `json:"Type"`
}

type libItemQuery struct {
	Items            []libItem `json:"Items"`
	TotalRecordCount *int64    `json:"TotalRecordCount"`
}

type embyCursor struct {
	offset   int
	types    string
	pageSize int // non-zero only after a timeout retry reduced the page size
}

func (c embyCursor) encode() string {
	v := url.Values{"v": {"1"}, "o": {strconv.Itoa(c.offset)}, "t": {c.types}}
	if c.pageSize > 0 {
		v.Set("n", strconv.Itoa(c.pageSize))
	}
	return v.Encode()
}

func decodeEmbyCursor(s string) (embyCursor, error) {
	bad := errors.New("unrecognized cursor")
	v, err := url.ParseQuery(s)
	if err != nil || v.Get("v") != "1" {
		return embyCursor{}, bad
	}
	o, err := strconv.Atoi(v.Get("o"))
	if err != nil || o < 0 {
		return embyCursor{}, bad
	}
	t := v.Get("t")
	for _, known := range embyListTypes {
		if known == t {
			// "n" was added after the initial cursor format. Empty or absent
			// values retain the caller's requested page size so saved v1 cursors
			// remain valid.
			n := 0
			if raw := v.Get("n"); raw != "" {
				n, err = strconv.Atoi(raw)
				if err != nil || n < 1 || n > embyMaxPage {
					return embyCursor{}, bad
				}
			}
			return embyCursor{offset: o, types: t, pageSize: n}, nil
		}
	}
	return embyCursor{}, bad
}

// LibraryItems implements providers.LibraryItemLister.
func (p *Provider) LibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	// A v=2 cursor is explicitly local. Its position means nothing to the API,
	// so a local listing is only ever continued locally or started over.
	resumed := isLocalCatalogCursor(req.Cursor)
	if resumed || (req.Cursor == "" && strings.TrimSpace(p.cfg.LocalDB) != "") {
		// Part of the page budget is kept for the API, in case it is needed.
		localCtx, cancel := embyAttemptContext(ctx, 2)
		page, err := p.localCatalogItems(localCtx, req)
		cancel()
		if err == nil {
			p.catalogRecovered()
			return page, nil
		}
		if errors.Is(ctx.Err(), context.Canceled) || !p.catalogGivesWay(err, resumed) {
			return providers.LibraryItemsPage{}, err
		}
		p.logger().Warn("local catalog unavailable; using Emby API", "restarted", resumed, "err", err)
		// From the first item: a complete listing keeps removal detection
		// correct, whatever part of it had been read locally.
		req.Cursor = ""
	}
	return p.apiLibraryItems(ctx, req)
}

func (p *Provider) apiLibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	const op = "GET /Items"
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	if req.LibraryID == "" {
		return providers.LibraryItemsPage{}, providers.Unsupported(op + " (all libraries)")
	}
	if !embyID.MatchString(req.LibraryID) {
		return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("invalid library id")}
	}
	requestedLimit := req.Limit
	if requestedLimit <= 0 || requestedLimit > embyMaxPage {
		requestedLimit = embyMaxPage
	}
	var cur embyCursor
	if req.Cursor == "" {
		types, ok, err := p.listTypes(ctx, req.LibraryID)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		if !ok {
			return providers.LibraryItemsPage{Items: []providers.LibraryItem{}}, nil
		}
		cur.types = types
	} else {
		c, err := decodeEmbyCursor(req.Cursor)
		if err != nil {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
		}
		cur = c
	}
	limit := requestedLimit
	if cur.pageSize > 0 {
		limit = cur.pageSize
	}
	q := url.Values{
		"ParentId":         {req.LibraryID},
		"Recursive":        {"true"},
		"IncludeItemTypes": {cur.types},
		"Fields":           {embyItemFields},
		"SortBy":           {"DateCreated,SortName"},
		"SortOrder":        {"Ascending"},
		"StartIndex":       {strconv.Itoa(cur.offset)},
		"Limit":            {strconv.Itoa(limit)},
		// The total is only read from the first page; skipping it afterwards
		// avoids a count query on every page of a large scan.
		"EnableTotalRecordCount": {strconv.FormatBool(cur.offset == 0)},
		"EnableImages":           {"false"},
		"EnableUserData":         {"false"},
	}
	if embyChangedSince && !req.ChangedSince.IsZero() {
		q.Set("MinDateLastSaved", req.ChangedSince.UTC().Format(embyISO))
	}
	var (
		res       libItemQuery
		pageLimit = limit
	)
	for attempt := 0; attempt < embyPageAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return providers.LibraryItemsPage{}, err
		}
		q.Set("Limit", strconv.Itoa(pageLimit))
		attemptCtx, cancel := embyAttemptContext(ctx, embyPageAttempts-attempt)
		res = libItemQuery{}
		err := p.catalogClient.Do(attemptCtx, http.MethodGet, "/Items", q, nil, &res)
		cancel()
		if err == nil {
			break
		}
		if ctx.Err() != nil || !embyPageTimeout(err) || attempt == embyPageAttempts-1 {
			return providers.LibraryItemsPage{}, err
		}
		pageLimit = max(min(embyMinRetryPage, pageLimit), pageLimit/2)
	}
	page := providers.LibraryItemsPage{Items: make([]providers.LibraryItem, 0, len(res.Items))}
	if cur.offset == 0 {
		page.Total = res.TotalRecordCount
	}
	for i := range res.Items {
		if it, ok := mapLibItem(&res.Items[i]); ok {
			page.Items = append(page.Items, it)
		}
	}
	if len(res.Items) >= pageLimit {
		next := embyCursor{offset: cur.offset + len(res.Items), types: cur.types}
		if cur.pageSize > 0 || pageLimit < requestedLimit {
			next.pageSize = pageLimit
		}
		page.Next = next.encode()
	}
	return page, nil
}

// embyAttemptContext lets the first request use about 40 seconds of the
// library sync's 60 second page budget, reserving 20 seconds for one smaller
// retry. Without a caller deadline, retain the catalog client's 60 second
// timeout behavior.
func embyAttemptContext(ctx context.Context, attemptsRemaining int) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	remaining := time.Until(deadline)
	if attemptsRemaining > 1 && remaining > embyRetryReserve {
		remaining -= embyRetryReserve
	}
	return context.WithTimeout(ctx, remaining)
}

// embyPageTimeout is deliberately narrower than ErrUnreachable: credentials,
// HTTP status errors, connection failures and malformed responses must surface
// immediately rather than being retried as a smaller page.
func embyPageTimeout(err error) bool {
	if providers.KindOf(err) != providers.ErrUnreachable {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout") {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// embyISO is the date format of Emby's date-time query parameters (ISO-8601
// UTC with seven fraction digits, as the server writes its own DateCreated).
const embyISO = "2006-01-02T15:04:05.0000000Z"

// embyChangedSince says whether GET /Items MinDateLastSaved may be relied on.
// It is false: the parameter is in Emby's OpenAPI document, but its
// description there is a copy of MinPremiereDate's ("The minimum premiere
// date"), Emby is closed source so the comparison cannot be read, and no
// server answer has been recorded here. See "Incremental listing" in
// docs/research/emby-api.md. While false the filter is not sent, so an
// incremental sync can never silently miss changes: it gets the full listing.
// A variable (not a constant) so tests can exercise the request format.
var embyChangedSince = false

// SupportsChangedSince implements providers.IncrementalItemLister.
func (p *Provider) SupportsChangedSince() bool { return embyChangedSince }

// listTypes resolves the item types to list from the library's
// CollectionType (GET /Library/VirtualFolders/Query, matched on ItemId or
// Id as Libraries does).
func (p *Provider) listTypes(ctx context.Context, libraryID string) (string, bool, error) {
	var res virtualFolderQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Library/VirtualFolders/Query", nil, nil, &res); err != nil {
		return "", false, err
	}
	for _, f := range res.Items {
		if f.ItemID != libraryID && f.ID != libraryID {
			continue
		}
		t, ok := embyListTypes[lower(f.CollectionType)]
		return t, ok, nil
	}
	return "", false, &providers.Error{Kind: providers.ErrNotFound, Op: "GET /Library/VirtualFolders/Query",
		Err: errors.New("library not found"), Hint: "The library no longer exists on the server."}
}

func mapLibItem(d *libItem) (providers.LibraryItem, bool) {
	if d.ID == "" || d.LocationType == "Virtual" {
		return providers.LibraryItem{}, false // virtual items (missing episodes) have no media
	}
	typ := mapItemType(d.Type)
	if d.Type == "Series" {
		typ = providers.ItemSeries
	}
	it := providers.LibraryItem{
		ID:        d.ID,
		Type:      typ,
		Title:     d.Name,
		AddedAt:   d.DateCreated.Time,
		Container: d.Container,
		Bitrate:   max(d.Bitrate, 0),
		Width:     d.Width,
		Height:    d.Height,
		RuntimeMS: max(d.RunTimeTicks/ticksPerMS, 0),
	}
	if d.ProductionYear != nil && *d.ProductionYear > 0 {
		y := *d.ProductionYear
		it.Year = &y
	}
	switch d.Type {
	case "Episode":
		it.ParentID, it.ParentTitle = d.SeriesID, d.SeriesName
		it.SeasonNumber, it.EpisodeNumber = d.ParentIndexNumber, d.IndexNumber
	case "Audio":
		it.ParentID, it.ParentTitle = d.AlbumID, d.Album
	}
	streams := d.MediaStreams
	var srcTotal int64
	srcKnown := false
	for i, ms := range d.MediaSources {
		if i == 0 {
			if len(ms.MediaStreams) > 0 {
				streams = ms.MediaStreams
			}
			if it.Container == "" {
				it.Container = ms.Container
			}
			if it.Bitrate == 0 && ms.Bitrate > 0 {
				it.Bitrate = ms.Bitrate
			}
			if it.RuntimeMS == 0 && ms.RunTimeTicks > 0 {
				it.RuntimeMS = ms.RunTimeTicks / ticksPerMS
			}
		}
		if ms.Size != nil && *ms.Size > 0 {
			srcTotal += *ms.Size
			srcKnown = true
		}
	}
	switch {
	case srcKnown:
		it.SizeBytes = &srcTotal
	case d.Size != nil && *d.Size > 0:
		v := *d.Size
		it.SizeBytes = &v
	}
	var video *mediaStream
	for i := range streams {
		s := &streams[i]
		switch s.Type {
		case "Video":
			if video == nil || (s.IsDefault && !video.IsDefault) {
				video = s
			}
		case "Audio":
			if c := lower(strings.TrimSpace(s.Codec)); c != "" && !slices.Contains(it.AudioCodecs, c) {
				it.AudioCodecs = append(it.AudioCodecs, c)
			}
		}
	}
	if video != nil {
		it.VideoCodec = lower(video.Codec)
		if video.Width > 0 {
			it.Width, it.Height = video.Width, video.Height
		}
		it.HDR = hdrOf(video)
	} else {
		it.Width, it.Height = 0, 0
	}
	for _, g := range d.Genres {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(it.Genres, g) && len(it.Genres) < 50 {
			it.Genres = append(it.Genres, g)
		}
	}
	for _, pe := range d.People {
		if len(it.Actors) >= embyMaxActors {
			break
		}
		if pe.Type == "Actor" && strings.TrimSpace(pe.Name) != "" {
			it.Actors = append(it.Actors, strings.TrimSpace(pe.Name))
		}
	}
	for k, v := range d.ProviderIDs {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > 64 {
			continue
		}
		switch lower(k) {
		case "imdb":
			it.ProviderIDs.IMDb = v
		case "tmdb":
			it.ProviderIDs.TMDb = v
		case "tvdb":
			it.ProviderIDs.TVDb = v
		}
	}
	return it, true
}
