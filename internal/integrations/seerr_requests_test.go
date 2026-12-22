package integrations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

// TestSeerrRequests reads fixtures derived from seerr-api.yml (MediaRequest,
// MediaInfo, User) and the Seerr entities; see testdata/README.md.
func TestSeerrRequests(t *testing.T) {
	var lookups atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/request", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		if q.Get("take") != "50" || q.Get("skip") != "0" || q.Get("filter") != "all" || q.Get("sort") != "added" || q.Get("sortDirection") != "desc" {
			t.Errorf("unexpected query %v", q)
		}
		jsonHandler(fixture(t, "seerr_requests.json"))(w, r)
	})
	mux.HandleFunc("GET /api/v1/movie/603", func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		jsonHandler(fixture(t, "seerr_movie_603.json"))(w, r)
	})
	mux.HandleFunc("GET /api/v1/movie/424242", func(w http.ResponseWriter, _ *http.Request) {
		lookups.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /api/v1/tv/1399", func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		jsonHandler(fixture(t, "seerr_tv_1399.json"))(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := newChecker(t, "seerr", srv.URL, nil, map[string]string{"api_key": "k"})
	feed, ok := c.(RequestFeed)
	if !ok {
		t.Fatal("seerr checker is not a RequestFeed")
	}
	reqs, err := feed.Requests(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if lookups.Load() != 0 {
		t.Fatalf("listing looked up %d titles", lookups.Load())
	}
	feed.FillTitles(context.Background(), reqs)
	// The request without media is skipped: nothing to match on.
	if len(reqs) != 3 {
		t.Fatalf("got %d requests: %+v", len(reqs), reqs)
	}
	tv, movie, pending := reqs[0], reqs[1], reqs[2]
	if tv.ID != 4 || tv.Type != "tv" || tv.Status != "approved" || tv.MediaStatus != "partially_available" ||
		tv.TMDbID != 1399 || tv.TVDbID != 121361 || tv.Title != "Fantasy Saga" || tv.Year != 2011 || tv.AvailableAt != nil {
		t.Fatalf("tv: %+v", tv)
	}
	if tv.RequesterID != 7 || tv.RequesterName != "Robin" || len(tv.RequesterAliases) != 1 || tv.RequesterAliases[0] != "robin_j" {
		t.Fatalf("tv requester: %+v", tv)
	}
	if tv.RequestedAt != 1773133200000 {
		t.Fatalf("requested_at %d", tv.RequestedAt)
	}
	if movie.Status != "completed" || movie.MediaStatus != "available" || movie.IMDbID != "tt0133093" || !movie.Is4K ||
		movie.Title != "The Matrix" || movie.Year != 1999 || movie.AvailableAt == nil || *movie.AvailableAt != 1772440200000 {
		t.Fatalf("movie: %+v", movie)
	}
	if len(movie.RequesterAliases) != 2 || movie.RequesterAliases[0] != "alexq" || movie.RequesterAliases[1] != "AlexQ" {
		t.Fatalf("movie requester aliases: %v", movie.RequesterAliases)
	}
	// No details exist for 424242 (404): the request is kept without a title.
	if pending.Status != "pending" || pending.MediaStatus != "pending" || pending.Title != "" || pending.TMDbID != 424242 {
		t.Fatalf("pending: %+v", pending)
	}

	// Titles are cached: a second call looks up nothing.
	before := lookups.Load()
	feed.FillTitles(context.Background(), reqs)
	if lookups.Load() != before {
		t.Fatalf("title lookups repeated: %d -> %d", before, lookups.Load())
	}

	bad := newChecker(t, "seerr", srv.URL, nil, map[string]string{"api_key": "bad"}).(RequestFeed)
	if _, err := bad.Requests(context.Background(), 10); err == nil {
		t.Fatal("expected an authentication error")
	}
}

func TestSeerrRequestsPaging(t *testing.T) {
	var skips []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/request", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		skips = append(skips, q.Get("skip")+"/"+q.Get("take"))
		n := 50
		if q.Get("skip") == "50" {
			n = 10 // second page is short: stop
		}
		body := `{"results":[`
		for i := 0; i < n; i++ {
			if i > 0 {
				body += ","
			}
			body += `{"id":1,"status":2,"type":"movie","createdAt":"2026-01-01T00:00:00.000Z","media":{"tmdbId":` + url.QueryEscape("5") + `,"status":2},"requestedBy":{"id":1,"displayName":"A"}}`
		}
		_, _ = w.Write([]byte(body + `]}`))
	})
	mux.HandleFunc("GET /api/v1/movie/5", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	feed := newChecker(t, "seerr", srv.URL, nil, map[string]string{"api_key": "k"}).(RequestFeed)
	reqs, err := feed.Requests(context.Background(), 120)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 60 || len(skips) != 2 || skips[0] != "0/50" || skips[1] != "50/50" {
		t.Fatalf("got %d requests, pages %v", len(reqs), skips)
	}
}
