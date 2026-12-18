package main

// TEST FIXTURE ONLY. The per-item library listing: GET /Items with
// parentId, recursive, includeItemTypes, fields (DateCreated, Genres,
// MediaSources, MediaStreams, People, ProviderIds), startIndex and limit,
// as internal/providers/jellyfin requests it. Item shapes follow
// internal/providers/jellyfin/testdata/library_items.json (BaseItemDto with
// MediaSources, People and ProviderIds), not a live server.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// LibraryItemSpec is what a test sends to PUT /control/{key}/library to
// describe one library item. Movies go to the Movies library; episodes go
// to Shows together with a Series item for their series. An item has the
// same id as a session with the same kind, series and title, so plays
// match tracked items.
type LibraryItemSpec struct {
	Kind       string   `json:"kind"` // "movie" (default) or "episode"
	Title      string   `json:"title"`
	Series     string   `json:"series"`
	Season     int      `json:"season"`
	Episode    int      `json:"episode"`
	Year       int      `json:"year"`
	SizeMB     int64    `json:"size_mb"`    // 0 = size not reported
	Resolution string   `json:"resolution"` // "4k" or "1080p" (default)
	Genres     []string `json:"genres"`
	Actors     []string `json:"actors"`
	IMDb       string   `json:"imdb"`
}

type libItem struct {
	spec  LibraryItemSpec
	added time.Time
}

func (f *Fake) putLibrary(w http.ResponseWriter, r *http.Request) {
	var specs []LibraryItemSpec
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&specs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(r)
	if s == nil {
		http.NotFound(w, r)
		return
	}
	old := map[string]time.Time{}
	for _, it := range s.library {
		old[libKey(it.spec)] = it.added
	}
	now := time.Now().UTC()
	next := make([]libItem, 0, len(specs))
	for _, sp := range specs {
		if sp.Kind == "" {
			sp.Kind = "movie"
		}
		if sp.Kind == "episode" && sp.Series == "" {
			sp.Series = "Example Show"
		}
		added, ok := old[libKey(sp)]
		if !ok {
			added = now
		}
		next = append(next, libItem{spec: sp, added: added})
	}
	s.library = next
	w.WriteHeader(http.StatusNoContent)
}

func libKey(sp LibraryItemSpec) string {
	return itemKey(SessionSpec{Kind: sp.Kind, Series: sp.Series, Title: sp.Title})
}

// listLibrary answers GET /Items for the item listing.
func (f *Fake) listLibrary(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	q := r.URL.Query()
	parent := q.Get("parentId")
	types := strings.Split(q.Get("includeItemTypes"), ",")
	var all []map[string]any
	switch parent {
	case fakeID("library", s.key, "movies"):
		for _, it := range s.library {
			if it.spec.Kind == "movie" && slices.Contains(types, "Movie") {
				all = append(all, libDTO(it))
			}
		}
	case fakeID("library", s.key, "shows"):
		seen := map[string]bool{}
		for _, it := range s.library {
			if it.spec.Kind != "episode" {
				continue
			}
			if !seen[it.spec.Series] && slices.Contains(types, "Series") {
				seen[it.spec.Series] = true
				all = append(all, seriesDTO(it))
			}
			if slices.Contains(types, "Episode") {
				all = append(all, libDTO(it))
			}
		}
	default:
		http.Error(w, "Item not found", http.StatusNotFound)
		return
	}
	start, _ := strconv.Atoi(q.Get("startIndex"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = len(all)
	}
	start = min(max(start, 0), len(all))
	end := min(start+limit, len(all))
	out := map[string]any{"Items": append([]map[string]any{}, all[start:end]...), "StartIndex": start}
	if q.Get("enableTotalRecordCount") != "false" {
		out["TotalRecordCount"] = len(all)
	}
	writeJSON(w, out)
}

func seriesDTO(it libItem) map[string]any {
	return map[string]any{
		"Name": it.spec.Series, "Id": fakeID("series", it.spec.Series), "Type": "Series", "LocationType": "FileSystem",
		"DateCreated": it.added.Format(time.RFC3339Nano), "Genres": nonNil(it.spec.Genres), "People": people(it.spec.Actors),
		"ProviderIds": map[string]string{},
	}
}

func libDTO(it libItem) map[string]any {
	sp := it.spec
	session := withDefaults(SessionSpec{Kind: sp.Kind, Title: sp.Title, Series: sp.Series, Season: sp.Season, Episode: sp.Episode, Year: sp.Year})
	d := itemDTO(session, int64(session.RuntimeMinutes)*60*ticksPerSecond)
	if sp.Year == 0 {
		delete(d, "ProductionYear")
	}
	streams := []map[string]any{
		{"Type": "Video", "Index": 0, "Codec": "h264", "Width": 1920, "Height": 1080, "VideoRange": "SDR", "VideoRangeType": "SDR", "IsDefault": true},
		{"Type": "Audio", "Index": 1, "Codec": "aac", "Channels": 2, "IsDefault": true},
	}
	if strings.EqualFold(sp.Resolution, "4k") {
		streams = []map[string]any{
			{"Type": "Video", "Index": 0, "Codec": "hevc", "Width": 3840, "Height": 2160, "VideoRange": "HDR", "VideoRangeType": "HDR10",
				"ColorTransfer": "smpte2084", "IsDefault": true},
			{"Type": "Audio", "Index": 1, "Codec": "eac3", "Channels": 6, "IsDefault": true},
		}
	}
	src := map[string]any{"Id": d["Id"], "Container": "mkv", "MediaStreams": streams, "Bitrate": 9_800_000, "RunTimeTicks": d["RunTimeTicks"]}
	if sp.SizeMB > 0 {
		src["Size"] = sp.SizeMB << 20
	}
	d["MediaStreams"] = streams
	d["MediaSources"] = []map[string]any{src}
	d["DateCreated"] = it.added.Format(time.RFC3339Nano)
	d["LocationType"] = "FileSystem"
	d["Genres"] = nonNil(sp.Genres)
	d["People"] = people(sp.Actors)
	ids := map[string]string{}
	if sp.IMDb != "" {
		ids["Imdb"] = sp.IMDb
	}
	d["ProviderIds"] = ids
	delete(d, "ImageTags")
	return d
}

func people(actors []string) []map[string]any {
	out := []map[string]any{}
	for _, a := range actors {
		out = append(out, map[string]any{"Name": a, "Id": fakeID("person", a), "Type": "Actor"})
	}
	return out
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
