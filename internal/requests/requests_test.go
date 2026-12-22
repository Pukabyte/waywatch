package requests

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// The Seerr answers below are written from seerr-api.yml and the Seerr
// entities (see internal/integrations/testdata/README.md), not captured.
const requestsJSON = `{"pageInfo":{"pages":1,"pageSize":50,"results":6,"page":1},"results":[
 {"id":6,"status":2,"type":"movie","createdAt":"2026-06-01T10:00:00.000Z","media":{"tmdbId":900,"status":2},"requestedBy":{"id":3,"displayName":"Sam"}},
 {"id":5,"status":2,"type":"tv","createdAt":"2026-05-20T10:00:00.000Z","media":{"tmdbId":2000,"tvdbId":777,"status":5,"mediaAddedAt":"2026-05-21T10:00:00.000Z"},"requestedBy":{"id":2,"displayName":"Robin"}},
 {"id":4,"status":2,"type":"movie","createdAt":"2026-05-10T10:00:00.000Z","media":{"tmdbId":603,"status":5,"mediaAddedAt":"2026-05-11T10:00:00.000Z"},"requestedBy":{"id":1,"displayName":"Alex Q","username":"alexq"}},
 {"id":3,"status":2,"type":"movie","createdAt":"2026-05-01T10:00:00.000Z","media":{"tmdbId":111,"status":5},"requestedBy":{"id":1,"displayName":"Alex Q","username":"alexq"}},
 {"id":2,"status":2,"type":"movie","createdAt":"2026-04-01T10:00:00.000Z","media":{"tmdbId":222,"status":5},"requestedBy":{"id":4,"displayName":"Pat"}},
 {"id":1,"status":2,"type":"movie","createdAt":"2026-03-01T10:00:00.000Z","media":{"tmdbId":333,"status":5,"mediaAddedAt":"2026-03-02T10:00:00.000Z"},"requestedBy":{"id":4,"displayName":"Pat"}}
]}`

type env struct {
	t   *testing.T
	db  *database.DB
	svc *Service
	now time.Time

	mu      sync.Mutex
	lookups []string // titles asked of Seerr
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, now: time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/request", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, requestsJSON)
	})
	titles := map[string]string{
		"movie/900": `{"title":"Brand New","releaseDate":"2026-05-30"}`,
		"tv/2000":   `{"name":"Harbour Lights","firstAirDate":"2019-09-05"}`,
		"movie/603": `{"title":"The Matrix","releaseDate":"1999-03-30"}`,
		"movie/111": `{"title":"Café Society!","releaseDate":"2016-07-15"}`,
		"movie/222": `{"title":"Untitled Pat Film","releaseDate":"2010-01-01"}`,
		"movie/333": `{"title":"Old Favourite","releaseDate":"1985-06-01"}`,
	}
	for k, v := range titles {
		mux.HandleFunc("GET /api/v1/"+k, func(w http.ResponseWriter, r *http.Request) {
			e.mu.Lock()
			e.lookups = append(e.lookups, k)
			e.mu.Unlock()
			_, _ = io.WriteString(w, v)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := integrations.NewStore(db, box)
	if _, err := st.Create(ctx, integrations.Input{Kind: "seerr", Name: "Seerr", URL: srv.URL, Secrets: map[string]string{"api_key": "k"}}); err != nil {
		t.Fatal(err)
	}
	mgr := integrations.NewManager(st, events.NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)), integrations.Options{StartJitter: -1})
	e.db, e.svc = db, New(db, mgr)
	e.svc.now = func() time.Time { return e.now }
	e.svc.ttl = 0
	return e
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.W.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) server(id int64, name string) {
	e.exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(?,?,'jellyfin','http://x',x'00',1,1)`, id, name)
}

func (e *env) user(id, server int64, name string) {
	e.exec(`INSERT INTO media_users(id,server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,?,?,?,1,1)`, id, server, name, name)
}

func (e *env) item(server int64, remote, typ, title string, year any, parent string, added int64, tmdb, tvdb, imdb string) {
	e.exec(`INSERT INTO library_items(server_id,remote_id,item_type,title,year,parent_remote_id,added_at,tmdb_id,tvdb_id,imdb_id,first_seen_at,last_seen_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, server, remote, typ, title, year, parent, added, tmdb, tvdb, imdb, added, added)
}

func (e *env) play(server, user int64, userName, remote string, started int64, state string) {
	e.exec(`INSERT INTO plays(server_id,media_user_id,user_name,item_remote_id,started_at,last_seen_at,state) VALUES(?,?,?,?,?,?,?)`,
		server, user, userName, remote, started, started, state)
}

func byID(res *Result, id int64) *Entry {
	for i := range res.Requests {
		if res.Requests[i].ID == id {
			return &res.Requests[i]
		}
	}
	return nil
}

func TestRequestsJoinLibraryAndPlays(t *testing.T) {
	e := newEnv(t)
	day := 24 * time.Hour
	e.server(1, "Home")
	e.user(10, 1, "alexq") // matches the requester's Seerr username (a hint only)
	e.user(11, 1, "Jordan")
	e.user(12, 1, "Pat")

	// 603: matched by TMDb id, watched by Jordan only (not the requester).
	e.item(1, "m603", "movie", "The Matrix", 1999, "", ms(e.now.Add(-30*day)), "603", "", "")
	e.play(1, 11, "Jordan", "m603", ms(e.now.Add(-20*day)), "ended")
	e.play(1, 11, "Jordan", "m603", ms(e.now.Add(-10*day)), "ended")
	// 111: no ids on the item, matched by normalized title and year; only an
	// unfinished play exists, so it counts as unwatched.
	e.item(1, "m111", "movie", "Cafe Society", 2016, "", ms(e.now.Add(-40*day)), "", "", "")
	e.play(1, 10, "alexq", "m111", ms(e.now.Add(-39*day)), "playing")
	// 222: title only because the item has no year.
	e.item(1, "m222", "movie", "Untitled Pat Film", nil, "", ms(e.now.Add(-5*day)), "", "", "")
	// 333: matched by IMDb? no: request has no imdb id; matched by tmdb, watched by Pat who is the requester.
	e.item(1, "m333", "movie", "Old Favourite", 1985, "", ms(e.now.Add(-90*day)), "333", "", "")
	e.play(1, 12, "Pat", "m333", ms(e.now.Add(-80*day)), "ended")
	// Series 2000 matched by tvdb id (tmdb id absent on the item); episodes played by Robin's namesake.
	e.item(1, "s2000", "series", "Harbour Lights", 2019, "", ms(e.now.Add(-20*day)), "", "777", "")
	e.item(1, "e1", "episode", "Pilot", 2019, "s2000", ms(e.now.Add(-20*day)), "", "", "")
	e.item(1, "e2", "episode", "Second", 2019, "s2000", ms(e.now.Add(-20*day)), "", "", "")
	// 900 is not in the library at all.

	res, err := e.svc.List(context.Background(), Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 1 || !res.Sources[0].OK || res.Sources[0].Count != 6 || len(res.Requests) != 6 {
		t.Fatalf("sources %+v, %d requests", res.Sources, len(res.Requests))
	}
	if res.Requests[0].ID != 6 {
		t.Fatalf("newest first expected, got %d", res.Requests[0].ID)
	}

	matrix := byID(res, 4)
	if matrix.Match != MatchTMDb || !matrix.Tracked || matrix.Plays != 2 || !matrix.Watched || matrix.ViewerCount != 1 ||
		len(matrix.Viewers) != 1 || matrix.Viewers[0].Name != "Jordan" || matrix.Viewers[0].Plays != 2 {
		t.Fatalf("matrix: %+v", matrix)
	}
	if len(matrix.RequesterHints) != 1 || matrix.RequesterHints[0].Name != "alexq" || matrix.RequesterWatched == nil || *matrix.RequesterWatched {
		t.Fatalf("matrix requester hint: %+v", matrix.RequesterHints)
	}
	if matrix.AvailableSince == nil || *matrix.AvailableSince != ms(time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("available since: %v", matrix.AvailableSince)
	}

	cafe := byID(res, 3)
	if cafe.Match != MatchTitleYear || cafe.Watched || cafe.Plays != 0 || !cafe.UnwatchedOverdue {
		t.Fatalf("cafe: %+v", cafe)
	}
	if cafe.RequesterWatched == nil || *cafe.RequesterWatched {
		t.Fatalf("an unfinished play must not count: %+v", cafe.RequesterHints)
	}
	// No Seerr availability date: the library's added time is used.
	if cafe.AvailableSince == nil || *cafe.AvailableSince != *cafe.LibraryAddedAt || cafe.DaysAvailable == nil || *cafe.DaysAvailable != 40 {
		t.Fatalf("cafe availability: %+v", cafe)
	}

	pat := byID(res, 2)
	if pat.Match != MatchTitle || !pat.Tracked || pat.Watched || pat.UnwatchedOverdue /* only 5 days */ {
		t.Fatalf("title-only: %+v", pat)
	}
	old := byID(res, 1)
	if old.Match != MatchTMDb || !old.Watched || old.RequesterWatched == nil || !*old.RequesterWatched {
		t.Fatalf("old favourite: %+v", old)
	}

	show := byID(res, 5)
	if show.Match != MatchTVDb || len(show.Items) != 1 || show.Items[0].Type != "series" || show.Watched || show.RequesterHints == nil || len(show.RequesterHints) != 0 {
		t.Fatalf("show: %+v", show)
	}

	waiting := byID(res, 6)
	if waiting.Match != MatchNone || waiting.Tracked || waiting.Watched || waiting.UnwatchedOverdue || waiting.Title != "Brand New" {
		t.Fatalf("waiting: %+v", waiting)
	}
	if res.Summary.Total != 6 || res.Summary.InLibrary != 5 || res.Summary.Waiting != 1 || res.Summary.Watched != 2 || res.Summary.UnwatchedOverdue != 2 {
		t.Fatalf("summary %+v", res.Summary)
	}

	// Episodes of the series are played: now it counts as watched.
	e.play(1, 12, "Pat", "e2", ms(e.now.Add(-2*day)), "ended")
	res, _ = e.svc.List(context.Background(), Query{})
	if show = byID(res, 5); !show.Watched || show.Plays != 1 || show.UnwatchedOverdue {
		t.Fatalf("show after play: %+v", show)
	}

	// Filters and the day threshold.
	for filter, want := range map[string][]int64{"unwatched": {3}, "watched": {5, 4, 1}, "waiting": {6}} {
		res, err = e.svc.List(context.Background(), Query{Filter: filter})
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range res.Requests {
			got = append(got, r.ID)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %v want %v", filter, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v want %v", filter, got, want)
			}
		}
	}
	res, _ = e.svc.List(context.Background(), Query{Filter: "unwatched", UnwatchedDays: 3})
	if len(res.Requests) != 2 { // 111 and the 5 day old title-only match
		t.Fatalf("3 day threshold: %d", len(res.Requests))
	}
	if _, err := e.svc.List(context.Background(), Query{Filter: "bogus"}); err == nil {
		t.Fatal("bad filter accepted")
	}
}

func TestRequestsRespectServerScope(t *testing.T) {
	e := newEnv(t)
	e.server(1, "Home")
	e.server(2, "Other")
	e.user(20, 2, "Zed")
	e.item(2, "o603", "movie", "The Matrix", 1999, "", ms(e.now.Add(-30*24*time.Hour)), "603", "", "")
	e.play(2, 20, "Zed", "o603", ms(e.now.Add(-3*24*time.Hour)), "ended")

	res, err := e.svc.List(context.Background(), Query{Scope: []int64{1}})
	if err != nil {
		t.Fatal(err)
	}
	if m := byID(res, 4); m.Tracked || m.Plays != 0 || len(m.Items) != 0 {
		t.Fatalf("out of scope server leaked: %+v", m)
	}
	res, _ = e.svc.List(context.Background(), Query{Scope: []int64{2}})
	if m := byID(res, 4); !m.Tracked || m.Plays != 1 {
		t.Fatalf("in scope: %+v", m)
	}
	res, _ = e.svc.List(context.Background(), Query{Scope: []int64{}})
	if m := byID(res, 4); m.Tracked {
		t.Fatalf("empty scope: %+v", m)
	}
}

func TestSeerrFailureIsReportedPerSource(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	if _, err := e.svc.mgr.Store().Create(ctx, integrations.Input{Kind: "seerr", Name: "Broken", URL: srv.URL, Secrets: map[string]string{"api_key": "bad"}}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 2 || len(res.Requests) != 6 {
		t.Fatalf("sources %+v requests %d", res.Sources, len(res.Requests))
	}
	var failed int
	for _, s := range res.Sources {
		if !s.OK {
			failed++
			if s.Name != "Broken" || s.Error == "" {
				t.Fatalf("source %+v", s)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("failed sources %d", failed)
	}
}

// Seerr is asked only for titles the library cannot answer, and once.
func TestTitlesComeFromTheLibraryFirst(t *testing.T) {
	e := newEnv(t)
	e.server(1, "Home")
	e.item(1, "m603", "movie", "Matrix (library title)", 1999, "", 1, "603", "", "")
	e.item(1, "s2000", "series", "Harbour Lights", 2019, "", 1, "", "777", "")
	e.item(1, "ep", "episode", "Same id, other type", 2019, "s2000", 1, "111", "", "")
	e.item(1, "old", "movie", "Old Favourite", 1985, "", 1, "333", "", "")
	e.exec(`UPDATE library_items SET removed_at=5 WHERE remote_id='old'`)
	for range 2 {
		res, err := e.svc.List(context.Background(), Query{})
		if err != nil {
			t.Fatal(err)
		}
		if m := byID(res, 4); m.Match != MatchTMDb || m.Title != "Matrix (library title)" || m.Year != 1999 {
			t.Fatalf("matrix: %+v", m)
		}
		if m := byID(res, 5); m.Match != MatchTVDb || m.Title != "Harbour Lights" {
			t.Fatalf("show: %+v", m)
		}
		if m := byID(res, 3); m.Tracked || m.Title != "Café Society!" {
			t.Fatalf("episode id matched a movie request: %+v", m)
		}
		if m := byID(res, 1); m.Tracked || m.Title != "Old Favourite" {
			t.Fatalf("removed item matched: %+v", m)
		}
	}
	slices.Sort(e.lookups)
	if want := []string{"movie/111", "movie/222", "movie/333", "movie/900"}; !slices.Equal(e.lookups, want) {
		t.Fatalf("lookups = %v, want %v", e.lookups, want)
	}
}

// The titles must be read from the index alone, never from every item.
func TestTitleScanUsesOnlyTheIndex(t *testing.T) {
	e := newEnv(t)
	var a, b, c int
	var plan string
	if err := e.db.R.QueryRow(`EXPLAIN QUERY PLAN `+titleScan+`server_id IN (1,2)`).Scan(&a, &b, &c, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "COVERING INDEX library_items_requestable") {
		t.Fatalf("plan: %s", plan)
	}
}
