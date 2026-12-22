package integrations

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Seerr, Jellyseerr and Overseerr share one API (base path /api/v1,
// X-Api-Key header). Jellyseerr was renamed Seerr when the two projects
// merged; Overseerr is archived. Sources:
//   https://github.com/seerr-team/seerr/blob/develop/seerr-api.yml
//   https://github.com/seerr-team/seerr/blob/v2.7.3/jellyseerr-api.yml
//   https://github.com/sct/overseerr/blob/develop/overseerr-api.yml

func init() {
	Register(&Definition{
		Kind:           "seerr",
		Name:           "Seerr / Jellyseerr / Overseerr",
		Category:       CatRequests,
		Description:    "Request manager: request counts by status, open issues and update status. Its recent requests also feed the Requests page (who asked, whether it was watched).",
		URLPlaceholder: "http://192.168.1.10:5055",
		Docs:           "Settings > General > API Key.",
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: "string", Required: true, Secret: true, Description: "API key from Settings > General"},
		},
		Stats: []StatKey{StatRequestsTotal, StatRequestsPending, StatRequestsApproved, StatRequestsProcessing,
			StatRequestsAvailable, StatRequestsDeclined, StatRequestsCompleted, StatIssuesOpen, StatUpdateAvailable},
		APIReference: "https://github.com/seerr-team/seerr/blob/develop/seerr-api.yml",
		New: func(c Config) (Checker, error) {
			return &seerr{c: newClient(c, apiKeyHeader("X-Api-Key", c.Secret("api_key"))), titles: map[string]seerrTitle{}}, nil
		},
	})
}

type seerr struct {
	c      *client
	mu     sync.Mutex
	titles map[string]seerrTitle // "movie:603" -> title, filled by lookups
	missed map[string]time.Time  // lookups that failed, and when
}

// seerrStatus is GET /status. updateAvailable and commitsBehind are omitted
// by current Seerr unless its version check is enabled.
type seerrStatus struct {
	Version         string `json:"version"`
	UpdateAvailable *bool  `json:"updateAvailable"`
	RestartRequired *bool  `json:"restartRequired"`
}

// seerrRequestCount is GET /request/count; completed exists in Seerr only.
type seerrRequestCount struct {
	Total      *float64 `json:"total"`
	Pending    *float64 `json:"pending"`
	Approved   *float64 `json:"approved"`
	Declined   *float64 `json:"declined"`
	Processing *float64 `json:"processing"`
	Available  *float64 `json:"available"`
	Completed  *float64 `json:"completed"`
}

// seerrIssueCount is GET /issue/count (fields used).
type seerrIssueCount struct {
	Open *float64 `json:"open"`
}

func (s *seerr) Check(ctx context.Context) (*Result, error) {
	var st seerrStatus
	if err := s.c.getJSON(ctx, "/api/v1/status", nil, &st); err != nil {
		return nil, err
	}
	// /status needs no authentication; /request/count does, so it doubles as
	// the credential check.
	var rc seerrRequestCount
	if err := s.c.getJSON(ctx, "/api/v1/request/count", nil, &rc); err != nil {
		return nil, err
	}
	if rc.Total == nil {
		return nil, protocolErr("GET /api/v1/request/count", errors.New("no total in response"),
			"The URL answered, but not like Seerr, Jellyseerr or Overseerr. Check the URL.")
	}
	r := newResult()
	r.Version = st.Version
	setPtr(r, StatRequestsTotal, rc.Total)
	setPtr(r, StatRequestsPending, rc.Pending)
	setPtr(r, StatRequestsApproved, rc.Approved)
	setPtr(r, StatRequestsDeclined, rc.Declined)
	setPtr(r, StatRequestsProcessing, rc.Processing)
	setPtr(r, StatRequestsAvailable, rc.Available)
	setPtr(r, StatRequestsCompleted, rc.Completed)
	if st.UpdateAvailable != nil {
		r.set(StatUpdateAvailable, b2f(*st.UpdateAvailable))
	}
	if st.RestartRequired != nil && *st.RestartRequired {
		r.issue(HealthWarning, "Seerr", "A restart is required to apply settings changes.")
	}
	var ic seerrIssueCount
	if err := s.c.getJSON(ctx, "/api/v1/issue/count", nil, &ic); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read issue counts: "+Message(err))
	} else {
		setPtr(r, StatIssuesOpen, ic.Open)
	}
	return r, nil
}

func setPtr(r *Result, k StatKey, v *float64) {
	if v != nil {
		r.set(k, *v)
	}
}

// ---------------------------------------------------------------- requests

// SeerrRequest is one request as Seerr reports it, reduced to what Waywatch
// uses. Fields come from GET /api/v1/request (see seerr-api.yml, plus the
// MediaRequest, Media and User entities in the Seerr source for the fields
// the OpenAPI file leaves out: request type, media.mediaType, imdbId,
// mediaAddedAt and the user's display and platform names).
type SeerrRequest struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // movie or tv
	// Status is the request's: pending, approved, declined, failed,
	// completed or unknown.
	Status string `json:"status"`
	// MediaStatus is Seerr's view of availability: unknown, pending,
	// processing, partially_available, available or other (deleted or
	// blocklisted; the code differs between Seerr versions).
	MediaStatus string `json:"media_status"`
	TMDbID      int64  `json:"tmdb_id"`
	TVDbID      int64  `json:"tvdb_id,omitempty"`
	IMDbID      string `json:"imdb_id,omitempty"`
	// Title and Year come from a separate lookup (GET /movie/{id} or
	// /tv/{id}); they are empty when the lookup failed or was skipped.
	Title string `json:"title,omitempty"`
	Year  int    `json:"year,omitempty"`
	// RequestedAt and UpdatedAt are Unix milliseconds.
	RequestedAt int64 `json:"requested_at"`
	UpdatedAt   int64 `json:"updated_at,omitempty"`
	// AvailableAt is Seerr's media.mediaAddedAt: when it noticed the media
	// in the library. Nil when absent.
	AvailableAt *int64 `json:"available_at,omitempty"`
	Is4K        bool   `json:"is_4k,omitempty"`
	RequesterID int64  `json:"requester_id"`
	// RequesterName is Seerr's display name; RequesterAliases are the other
	// names the account carries (username, Plex and Jellyfin user names).
	RequesterName    string   `json:"requester_name"`
	RequesterAliases []string `json:"requester_aliases,omitempty"`
}

// RequestFeed is implemented by checkers that can list recent requests.
type RequestFeed interface {
	// Requests returns up to limit requests, newest first. The request list
	// carries no titles, so Title and Year are left empty.
	Requests(ctx context.Context, limit int) ([]SeerrRequest, error)
	// FillTitles sets Title and Year. Each title not looked up before costs
	// one call, so pass only the requests that need it.
	FillTitles(ctx context.Context, reqs []SeerrRequest)
}

type seerrTitle struct {
	title string
	year  int
}

// seerrRequestList is GET /request (take, skip, filter, sort, sortDirection).
type seerrRequestList struct {
	Results []struct {
		ID        int64  `json:"id"`
		Status    int    `json:"status"`
		Type      string `json:"type"`
		CreatedAt string `json:"createdAt"`
		UpdatedAt string `json:"updatedAt"`
		Is4K      bool   `json:"is4k"`
		Media     *struct {
			MediaType    string  `json:"mediaType"`
			TMDbID       int64   `json:"tmdbId"`
			TVDbID       *int64  `json:"tvdbId"`
			IMDbID       *string `json:"imdbId"`
			Status       int     `json:"status"`
			MediaAddedAt *string `json:"mediaAddedAt"`
		} `json:"media"`
		RequestedBy *struct {
			ID               int64   `json:"id"`
			DisplayName      string  `json:"displayName"`
			Username         string  `json:"username"`
			PlexUsername     *string `json:"plexUsername"`
			JellyfinUsername *string `json:"jellyfinUsername"`
		} `json:"requestedBy"`
	} `json:"results"`
}

const (
	seerrPageSize = 50
	// MaxSeerrRequests bounds one Requests call.
	MaxSeerrRequests = 200
	// seerrMaxLookups bounds title lookups per call; results are cached, so
	// the rest are filled by later calls.
	seerrMaxLookups = 100
	seerrMaxTitles  = 5000
	seerrRetryTitle = time.Minute
)

func seerrRequestStatus(n int) string {
	switch n {
	case 1:
		return "pending"
	case 2:
		return "approved"
	case 3:
		return "declined"
	case 4:
		return "failed"
	case 5:
		return "completed"
	}
	return "unknown"
}

func seerrMediaStatus(n int) string {
	switch n {
	case 1:
		return "unknown"
	case 2:
		return "pending"
	case 3:
		return "processing"
	case 4:
		return "partially_available"
	case 5:
		return "available"
	}
	return "other"
}

func parseSeerrTime(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// Requests implements RequestFeed.
func (s *seerr) Requests(ctx context.Context, limit int) ([]SeerrRequest, error) {
	if limit <= 0 || limit > MaxSeerrRequests {
		limit = MaxSeerrRequests
	}
	var out []SeerrRequest
	for skip := 0; len(out) < limit; skip += seerrPageSize {
		take := min(seerrPageSize, limit-len(out))
		var page seerrRequestList
		q := url.Values{"take": {strconv.Itoa(take)}, "skip": {strconv.Itoa(skip)}, "filter": {"all"},
			"sort": {"added"}, "sortDirection": {"desc"}}
		if err := s.c.getJSON(ctx, "/api/v1/request", q, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Results {
			if r.Media == nil || r.Media.TMDbID == 0 {
				continue // nothing to match on
			}
			typ := r.Type
			if typ == "" {
				typ = r.Media.MediaType
			}
			if typ != "movie" && typ != "tv" {
				continue
			}
			sr := SeerrRequest{ID: r.ID, Type: typ, Status: seerrRequestStatus(r.Status), MediaStatus: seerrMediaStatus(r.Media.Status),
				TMDbID: r.Media.TMDbID, RequestedAt: parseSeerrTime(r.CreatedAt), UpdatedAt: parseSeerrTime(r.UpdatedAt), Is4K: r.Is4K}
			if r.Media.TVDbID != nil {
				sr.TVDbID = *r.Media.TVDbID
			}
			if r.Media.IMDbID != nil {
				sr.IMDbID = *r.Media.IMDbID
			}
			if r.Media.MediaAddedAt != nil {
				if ms := parseSeerrTime(*r.Media.MediaAddedAt); ms > 0 {
					sr.AvailableAt = &ms
				}
			}
			if u := r.RequestedBy; u != nil {
				sr.RequesterID = u.ID
				sr.RequesterName = truncate(u.DisplayName, 100)
				for _, n := range []string{u.Username, deref(u.PlexUsername), deref(u.JellyfinUsername)} {
					n = truncate(strings.TrimSpace(n), 100)
					if n != "" && n != sr.RequesterName && !containsStr(sr.RequesterAliases, n) {
						sr.RequesterAliases = append(sr.RequesterAliases, n)
					}
				}
				if sr.RequesterName == "" && len(sr.RequesterAliases) > 0 {
					sr.RequesterName = sr.RequesterAliases[0]
				}
			}
			out = append(out, sr)
		}
		if len(page.Results) < take {
			break
		}
	}
	return out, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func containsStr(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// FillTitles implements RequestFeed from the cache, and looks up what is
// missing: GET /movie/{id} (title, releaseDate) or /tv/{id} (name,
// firstAirDate). After a failure the request is shown without a title, and
// the lookup is not repeated for a minute.
func (s *seerr) FillTitles(ctx context.Context, reqs []SeerrRequest) {
	type job struct {
		key, path string
		tv        bool
	}
	var jobs []job
	seen := map[string]bool{}
	s.mu.Lock()
	for i := range reqs {
		r := &reqs[i]
		key := r.Type + ":" + strconv.FormatInt(r.TMDbID, 10)
		if t, ok := s.titles[key]; ok {
			r.Title, r.Year = t.title, t.year
			continue
		}
		if at, ok := s.missed[key]; ok && time.Since(at) < seerrRetryTitle {
			continue
		}
		if !seen[key] && len(jobs) < seerrMaxLookups {
			seen[key] = true
			jobs = append(jobs, job{key, "/api/v1/" + r.Type + "/" + strconv.FormatInt(r.TMDbID, 10), r.Type == "tv"})
		}
	}
	s.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			var d struct {
				Title        string `json:"title"`
				ReleaseDate  string `json:"releaseDate"`
				Name         string `json:"name"`
				FirstAirDate string `json:"firstAirDate"`
			}
			err := s.c.getJSON(ctx, j.path, nil, &d)
			if ctx.Err() != nil {
				return // given up, not refused
			}
			t := seerrTitle{title: truncate(d.Title, 200), year: yearOf(d.ReleaseDate)}
			if j.tv {
				t = seerrTitle{title: truncate(d.Name, 200), year: yearOf(d.FirstAirDate)}
			}
			if err != nil || t.title == "" {
				s.mu.Lock()
				if s.missed == nil || len(s.missed) >= seerrMaxTitles {
					s.missed = map[string]time.Time{}
				}
				s.missed[j.key] = time.Now()
				s.mu.Unlock()
				return
			}
			s.mu.Lock()
			if len(s.titles) < seerrMaxTitles {
				s.titles[j.key] = t
			}
			s.mu.Unlock()
		}()
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range reqs {
		r := &reqs[i]
		if t, ok := s.titles[r.Type+":"+strconv.FormatInt(r.TMDbID, 10)]; ok {
			r.Title, r.Year = t.title, t.year
		}
	}
}

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil || y < 1800 || y > 2200 {
		return 0
	}
	return y
}
