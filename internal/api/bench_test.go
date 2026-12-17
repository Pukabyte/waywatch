package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Handler benchmarks against a synthetic dataset (internal/benchdata), sized
// by WAYWATCH_BENCH_PLAYS (default 100 000 plays). They call the handlers
// directly with an administrator principal, so they measure the query and
// encoding work without the HTTP stack or authentication.

type benchAPI struct {
	s   *Server
	db  *database.DB
	res *benchdata.Result
}

func newBenchAPI(b *testing.B) *benchAPI {
	b.Helper()
	// A private copy: exports write an audit log entry.
	db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), true)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Config: &config.Config{}, DB: db, Analytics: analytics.New(db), Log: log, Version: "bench"})
	return &benchAPI{s: s, db: db, res: res}
}

var benchAdmin = &auth.Principal{AccountID: 1, Username: "bench", Role: "admin", Permissions: []auth.Permission{auth.PermAll}}

func (a *benchAPI) run(b *testing.B, h func(http.ResponseWriter, *http.Request) error, target string, path ...string) {
	b.Helper()
	r := httptest.NewRequest("GET", target, nil)
	for i := 0; i+1 < len(path); i += 2 {
		r.SetPathValue(path[i], path[i+1])
	}
	r = r.WithContext(context.WithValue(r.Context(), principalKey, benchAdmin))
	w := httptest.NewRecorder()
	if err := h(w, r); err != nil {
		b.Fatalf("%s: %v", target, err)
	}
	if w.Code != 200 {
		b.Fatalf("%s: status %d", target, w.Code)
	}
}

func BenchmarkHistoryList(b *testing.B) {
	a := newBenchAPI(b)
	now := a.res.NowTime()
	from30 := now.AddDate(0, 0, -30).UnixMilli()
	cases := []struct{ name, query string }{
		{"default", ""},
		{"page-100", "offset=5000"},
		{"server", fmt.Sprintf("server_id=%d", a.res.ServerIDs[1])},
		{"user", "user_id=5"},
		{"last-30d", fmt.Sprintf("from=%d", from30)},
		{"provider", "provider=emby"},
		{"method", "method=transcode"},
		{"search", "q=Film+01"},
		{"sort-watched", "sort=watched_desc"},
		{"include-active", "include_active=1"},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				a.run(b, a.s.listHistory, "/api/v1/history?"+c.query)
			}
		})
	}
}

func BenchmarkHistoryGet(b *testing.B) {
	a := newBenchAPI(b)
	for b.Loop() {
		a.run(b, a.s.getHistory, "/api/v1/history/1", "id", "1")
	}
}

func BenchmarkHistoryExport(b *testing.B) {
	a := newBenchAPI(b)
	from := a.res.NowTime().AddDate(0, 0, -30).UnixMilli()
	for _, f := range []string{"csv", "json"} {
		b.Run(f+"/30d", func(b *testing.B) {
			var rows int64
			_ = a.db.R.QueryRow(`SELECT COUNT(*) FROM plays WHERE state='ended' AND started_at>=?`, from).Scan(&rows)
			for b.Loop() {
				a.run(b, a.s.exportHistory, fmt.Sprintf("/api/v1/history/export?format=%s&from=%d", f, from))
			}
			b.ReportMetric(float64(rows), "rows")
		})
	}
}

// BenchmarkStatsEndpoints covers the statistics handlers the dashboard and
// statistics pages call on load (default range: the last 30 days).
func BenchmarkStatsEndpoints(b *testing.B) {
	a := newBenchAPI(b)
	now := a.res.NowTime()
	rng := fmt.Sprintf("from=%d&to=%d", now.AddDate(0, 0, -30).UnixMilli(), now.UnixMilli())
	cases := []struct {
		name string
		h    func(http.ResponseWriter, *http.Request) error
		q    string
	}{
		{"summary", a.s.statsSummary, ""},
		{"timeseries", a.s.statsTimeseries, "&bucket=day"},
		{"breakdown-user", a.s.statsBreakdown, "&dimension=user"},
		{"top-movie", a.s.statsTop, "&kind=movie"},
		{"concurrency", a.s.statsConcurrency, "&bucket=day"},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				a.run(b, c.h, "/api/v1/stats?"+rng+c.q)
			}
		})
	}
}

func BenchmarkUserList(b *testing.B) {
	a := newBenchAPI(b)
	for _, c := range []struct{ name, query string }{
		{"default", ""}, {"page-5", "offset=200"}, {"search", "q=bench-user-01"},
	} {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				a.run(b, a.s.listUsers, "/api/v1/users?"+c.query)
			}
		})
	}
}
