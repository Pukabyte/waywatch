package plex

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Library items (providers.LibraryItemLister).
//
// Each library is read with GET /library/sections/{id}/all?type=<n>, paged
// with X-Plex-Container-Start and X-Plex-Container-Size (reference: Library →
// Get items in the section; API Info → Pagination). The metadata types come
// from the section type: movie sections list movies (1), show sections list
// shows (2, as series) and then episodes (4), music sections list tracks
// (10). Photo and other sections have no playable items to track.
//
// Fields come from the reference's Metadata, Media, Part and Stream schemas
// and its section listing example: Media.container, videoCodec, audioCodec,
// width, height and bitrate (kbps), Part.size (bytes), Genre and Role tags,
// and Guid tags whose ids have the form "imdb://…", "tmdb://…", "tvdb://…".
// HDR is only known when the listing includes the video Stream (colorTrc);
// the reference does not say whether section listings include streams.
// Part.file (the server's file path) is asked to be left out with the
// documented excludeFields argument and is never read.

const (
	libItemsMaxPage     = 200
	libItemsDefaultPage = 100
	libItemsMaxOffset   = 50_000_000
	maxActors           = 20
)

var sectionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// sectionPhases maps a section type to the metadata types listed, in order.
var sectionPhases = map[string][]string{
	"movie":  {"1"},
	"show":   {"2", "4"},
	"artist": {"10"},
}

var validPhaseType = map[string]bool{"1": true, "2": true, "4": true, "10": true}

// libCursor is the position in a listing: the metadata types to list, the
// index of the current one and the offset within it. Encoded as
// "v1:<types>:<phase>:<offset>", for example "v1:2,4:1:400".
type libCursor struct {
	types  []string
	phase  int
	offset int
}

func (c libCursor) encode() string {
	return "v1:" + strings.Join(c.types, ",") + ":" + strconv.Itoa(c.phase) + ":" + strconv.Itoa(c.offset)
}

func decodeLibCursor(s string) (libCursor, error) {
	if len(s) > 64 {
		return libCursor{}, errors.New("cursor too long")
	}
	parts := strings.Split(s, ":")
	if len(parts) != 4 || parts[0] != "v1" {
		return libCursor{}, errors.New("unknown cursor format")
	}
	types := strings.Split(parts[1], ",")
	if len(types) == 0 || len(types) > 2 {
		return libCursor{}, errors.New("invalid cursor types")
	}
	for _, t := range types {
		if !validPhaseType[t] {
			return libCursor{}, fmt.Errorf("invalid cursor type %q", t)
		}
	}
	phase, err := strconv.Atoi(parts[2])
	if err != nil || phase < 0 || phase >= len(types) {
		return libCursor{}, errors.New("invalid cursor phase")
	}
	offset, err := strconv.Atoi(parts[3])
	if err != nil || offset < 0 || offset > libItemsMaxOffset {
		return libCursor{}, errors.New("invalid cursor offset")
	}
	return libCursor{types: types, phase: phase, offset: offset}, nil
}

// apiLibraryItems returns one page of a library section.
func (p *Provider) apiLibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	const op = "GET /library/sections/{id}/all"
	if req.LibraryID == "" {
		return providers.LibraryItemsPage{}, providers.Unsupported(op + " (all libraries)")
	}
	if !sectionIDPattern.MatchString(req.LibraryID) {
		return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("invalid library id")}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = libItemsDefaultPage
	}
	if limit > libItemsMaxPage {
		limit = libItemsMaxPage
	}
	first := req.Cursor == ""
	var cur libCursor
	if first {
		typ, err := p.sectionType(ctx, req.LibraryID)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		phases, ok := sectionPhases[typ]
		if !ok {
			return providers.LibraryItemsPage{Items: []providers.LibraryItem{}}, nil
		}
		cur.types = phases
	} else {
		c, err := decodeLibCursor(req.Cursor)
		if err != nil {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
		}
		cur = c
	}

	typ := cur.types[cur.phase]
	q := pageQuery(cur.offset, limit)
	q.Set("type", typ)
	q.Set("excludeFields", "file")
	setUpdatedSince(q, req.ChangedSince)
	var mc metadataContainer
	if err := p.get(ctx, "/library/sections/"+url.PathEscape(req.LibraryID)+"/all", q, &mc); err != nil {
		return providers.LibraryItemsPage{}, err
	}
	rows := mc.MediaContainer.Metadata
	page := providers.LibraryItemsPage{Items: make([]providers.LibraryItem, 0, len(rows))}
	for i := range rows {
		if it, ok := mapLibraryItem(&rows[i], typ, req.LibraryID); ok {
			page.Items = append(page.Items, it)
		}
	}

	// Total of the whole listing, on the first page only: this phase's
	// totalSize plus a size-0 count of each later phase.
	if first && mc.MediaContainer.TotalSize != nil && *mc.MediaContainer.TotalSize >= 0 {
		total := int64(*mc.MediaContainer.TotalSize)
		for _, t := range cur.types[1:] {
			n := p.countItems(ctx, req.LibraryID, t)
			if n == nil {
				total = -1
				break
			}
			total += *n
		}
		if total >= 0 {
			page.Total = &total
		}
	}

	// The reference says a response may hold fewer items than requested
	// and must be checked. With a reported total, continue until it is
	// reached; without one, until a short page. An empty page always ends
	// the phase so a misbehaving server cannot loop.
	next := cur.offset + len(rows)
	var more bool
	switch ts := mc.MediaContainer.TotalSize; {
	case len(rows) == 0:
		more = false
	case ts != nil:
		more = int64(next) < int64(*ts)
	default:
		more = len(rows) >= limit
	}
	switch {
	case more && next <= libItemsMaxOffset:
		page.Next = libCursor{types: cur.types, phase: cur.phase, offset: next}.encode()
	case cur.phase+1 < len(cur.types):
		page.Next = libCursor{types: cur.types, phase: cur.phase + 1}.encode()
	}
	return page, nil
}

// SupportsChangedSince implements providers.IncrementalItemLister. The API path
// filters with updatedAt and the local path with metadata_items.updated_at
// (docs/research/plex-api.md, "Incremental listing").
func (p *Provider) SupportsChangedSince() bool { return true }

// setUpdatedSince limits a section listing to items whose updatedAt is at or
// after since. updatedAt moves on every change and starts at the time an item
// is created, so one filter covers added and changed items. The operator is
// ">>" (is after) and, by the account of the live probes, strict, so the bound
// is one second earlier than since: whole seconds make that exactly "at or
// after", and a server that treats ">>" as inclusive only returns one extra
// second of items.
func setUpdatedSince(q url.Values, since time.Time) {
	if since.IsZero() {
		return
	}
	q.Set("updatedAt>>", strconv.FormatInt(since.Unix()-1, 10))
}

// sectionType returns the type of a library section ("movie", "show",
// "artist", "photo", …) from GET /library/sections/all.
func (p *Provider) sectionType(ctx context.Context, id string) (string, error) {
	var raw sectionsDTO
	if err := p.get(ctx, "/library/sections/all", nil, &raw); err != nil {
		return "", err
	}
	for _, d := range raw.MediaContainer.Directory {
		if string(d.Key) == id {
			return d.Type, nil
		}
	}
	return "", &providers.Error{Kind: providers.ErrNotFound, Op: "GET /library/sections/all", Hint: "The library no longer exists on this Plex server."}
}

// mapLibraryItem maps one row of a section listing. listed is the metadata
// type number that was requested; rows of other kinds are skipped.
func mapLibraryItem(m *metadataDTO, listed, libraryID string) (providers.LibraryItem, bool) {
	id := string(m.RatingKey)
	if id == "" {
		return providers.LibraryItem{}, false
	}
	var t providers.ItemType
	if listed == "2" {
		if !strings.EqualFold(m.Type, "show") {
			return providers.LibraryItem{}, false
		}
		t = providers.ItemSeries
	} else {
		t = itemType(m.Type, m.Subtype, bool(m.Live))
		switch t {
		case providers.ItemMovie, providers.ItemEpisode, providers.ItemTrack, providers.ItemVideo:
		default:
			return providers.LibraryItem{}, false
		}
	}
	it := providers.LibraryItem{ID: id, Type: t, LibraryID: libraryID, Title: m.Title}
	if m.Year != nil && *m.Year > 0 {
		y := int(*m.Year)
		it.Year = &y
	}
	if m.AddedAt > 0 {
		it.AddedAt = time.Unix(int64(m.AddedAt), 0).UTC()
	}
	if m.Duration > 0 {
		it.RuntimeMS = int64(m.Duration)
	}
	switch t {
	case providers.ItemEpisode:
		it.ParentID = string(m.GrandparentRatingKey)
		it.ParentTitle = m.GrandparentTitle
		if m.ParentIndex != nil && *m.ParentIndex >= 0 {
			v := int(*m.ParentIndex)
			it.SeasonNumber = &v
		}
		if m.Index != nil && *m.Index >= 0 {
			v := int(*m.Index)
			it.EpisodeNumber = &v
		}
	case providers.ItemTrack:
		it.ParentID = string(m.ParentRatingKey) // the album
		it.ParentTitle = m.ParentTitle
	}
	fillMedia(&it, m.Media)
	for _, g := range m.Genre {
		if g.Tag != "" {
			it.Genres = append(it.Genres, g.Tag)
		}
	}
	for _, r := range m.Role {
		if len(it.Actors) == maxActors {
			break
		}
		if r.Tag != "" {
			it.Actors = append(it.Actors, r.Tag)
		}
	}
	for _, g := range m.Guid {
		scheme, val, ok := strings.Cut(string(g.ID), "://")
		if !ok || val == "" {
			continue
		}
		switch scheme {
		case "imdb":
			it.ProviderIDs.IMDb = val
		case "tmdb":
			it.ProviderIDs.TMDb = val
		case "tvdb":
			it.ProviderIDs.TVDb = val
		}
	}
	return it, true
}

// fillMedia takes format details from the first version and adds up the
// part sizes of every version.
func fillMedia(it *providers.LibraryItem, media []mediaDTO) {
	var size int64
	for _, med := range media {
		for _, pt := range med.Part {
			if pt.Size > 0 {
				size += int64(pt.Size)
			}
		}
	}
	if size > 0 {
		it.SizeBytes = &size
	}
	if len(media) == 0 {
		return
	}
	med := &media[0]
	it.Container = strings.ToLower(med.Container)
	it.VideoCodec = strings.ToLower(med.VideoCodec)
	it.Width, it.Height = int(med.Width), int(med.Height)
	if med.Bitrate > 0 {
		it.Bitrate = int64(med.Bitrate) * 1000
	}
	var video *streamDTO
	seen := map[string]bool{}
	for pi := range med.Part {
		for si := range med.Part[pi].Stream {
			st := &med.Part[pi].Stream[si]
			switch st.StreamType {
			case 1:
				if video == nil {
					video = st
				}
			case 2:
				if c := strings.ToLower(st.Codec); c != "" && !seen[c] {
					seen[c] = true
					it.AudioCodecs = append(it.AudioCodecs, c)
				}
			}
		}
	}
	if len(it.AudioCodecs) == 0 && med.AudioCodec != "" {
		it.AudioCodecs = []string{strings.ToLower(med.AudioCodec)}
	}
	if video != nil {
		if it.Width == 0 && it.Height == 0 {
			it.Width, it.Height = int(video.Width), int(video.Height)
		}
		if it.VideoCodec == "" {
			it.VideoCodec = strings.ToLower(video.Codec)
		}
		it.HDR = dynamicRange(video.ColorTrc)
	}
	if it.Width < 0 || it.Height < 0 {
		it.Width, it.Height = 0, 0
	}
}
