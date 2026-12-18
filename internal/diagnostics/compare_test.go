package diagnostics

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

func TestClassifyCacheAndVerdict(t *testing.T) {
	for in, want := range map[string]string{
		"HIT": CacheHit, "hit": CacheHit, "MISS": CacheMiss, "EXPIRED": CacheMiss, "STALE": CacheHit, "UPDATING": CacheHit,
		"REVALIDATED": CacheRevalidated, "BYPASS": CacheUncacheable, "DYNAMIC": CacheUncacheable, "NONE": CacheUncacheable,
		"TCP_HIT": CacheHit, "TCP_REMOTE_HIT": CacheHit, "TCP_MISS": CacheMiss, "PRIVATE_NOSTORE": CacheUncacheable, "CONFIG_NOCACHE": CacheUncacheable,
		"Hit from cloudfront": CacheHit, "Miss from cloudfront": CacheMiss, "Error from cloudfront": CacheOther,
		"HIT, HIT": CacheHit, "MISS, HIT": CacheOther, "Hit from child, Miss from parent": CacheOther,
		"RefreshHit": CacheRevalidated, "something": CacheOther, "": "",
	} {
		if got := ClassifyCache(in); got != want {
			t.Errorf("ClassifyCache(%q) = %q, want %q", in, got, want)
		}
	}
	p := func(class string) *Probe { return &Probe{CacheClass: class} }
	for _, c := range []struct {
		a, b *Probe
		want string
	}{
		{p(CacheMiss), p(CacheHit), VerdictCachedOnRepeat},
		{p(CacheHit), p(CacheHit), VerdictCached},
		{p(CacheMiss), p(CacheUncacheable), VerdictNotCached},
		{p(""), p(""), VerdictNoHeaders},
		{p(CacheHit), p(CacheMiss), VerdictInconclusive},
		{p(CacheOther), p(CacheHit), VerdictInconclusive},
		{&Probe{Error: "x"}, p(CacheHit), VerdictInconclusive},
	} {
		if got := CacheVerdict(c.a, c.b); got != c.want {
			t.Errorf("%+v %+v: %s, want %s", c.a, c.b, got, c.want)
		}
	}
	// Age: positive values are cache evidence (RFC 9111 §5.1), 0 is not.
	pr := &Probe{}
	probeCache(pr, http.Header{"Age": {"120"}})
	if pr.CacheClass != CacheHit || pr.CacheHeader != "age" {
		t.Fatalf("age 120: %+v", pr)
	}
	pr = &Probe{}
	probeCache(pr, http.Header{"Age": {"0"}, "Via": {"1.1 varnish"}})
	if pr.CacheClass != "" {
		t.Fatalf("age 0 or Via alone must not claim caching: %+v", pr)
	}
	if c := DetectCDN(map[string]string{"x-served-by": "cache-iad-kiad7000025-IAD, cache-ams21028-AMS"}); c == nil || c.Provider != "Fastly" || c.POP != "AMS" {
		t.Fatalf("fastly: %+v", c)
	}
}

// TestLiveCDNHeaders replays response headers recorded from public CDNs on
// 2026-12-18 (see docs/research/live-verification.md).
func TestLiveCDNHeaders(t *testing.T) {
	for _, c := range []struct {
		name               string
		h                  http.Header
		provider, pop      string
		header, cacheClass string
	}{
		{"jsDelivr (Cloudflare in front of Fastly)", http.Header{
			"Cf-Cache-Status": {"HIT"}, "Cf-Ray": {"a6c0344549174184-DFW"}, "X-Cache": {"HIT, HIT"}, "Age": {"2133313"},
			"X-Served-By": {"cache-fra-etou8220022-FRA, cache-dfw-kdfw8210023-DFW"}, "Server": {"cloudflare"},
		}, "Cloudflare", "DFW", "cf-cache-status", CacheHit},
		{"cdnjs (Cloudflare)", http.Header{
			"Cf-Cache-Status": {"HIT"}, "Cf-Ray": {"a6c0344a4a5b69c5-DFW"}, "Age": {"288939"}, "Server": {"cloudflare"},
		}, "Cloudflare", "DFW", "cf-cache-status", CacheHit},
		{"python.org (Fastly, own Varnish tiers)", http.Header{
			"X-Cache": {"MISS, HIT, HIT"}, "X-Cache-Hits": {"0, 2341, 0"}, "Via": {"1.1 varnish, 1.1 varnish, 1.1 varnish"},
			"X-Served-By": {"cache-iad-kiad7000123-IAD, cache-iad-kiad7000123-IAD, cache-iad-kiad7000123-IAD, cache-iah17279-IAH"},
		}, "Fastly", "IAH", "x-cache", CacheHit},
		{"Fastly, newer node name last", http.Header{
			"X-Cache": {"MISS, MISS"}, "X-Served-By": {"cache-iad-kiad7000123-IAD, cache-dfw-kdfw8210023-DFW"},
		}, "Fastly", "DFW", "x-cache", CacheMiss},
		{"raw.githubusercontent.com (Fastly)", http.Header{
			"X-Cache": {"MISS"}, "X-Served-By": {"cache-iah1720098-IAH"}, "Via": {"1.1 varnish"},
		}, "Fastly", "IAH", "x-cache", CacheMiss},
		{"AWS docs (CloudFront)", http.Header{
			"X-Cache": {"Hit from cloudfront"}, "X-Amz-Cf-Pop": {"DFW59-P6"}, "Age": {"198"},
			"X-Amz-Cf-Id": {"VJ4egKViccw96MyrbrQE0JbeR4mIL_Sc06k9SeAdwkutLxV24ahjHA=="},
			"Via":         {"1.1 313e1f500ddb4ef72e89d0ae9eb17a5e.cloudfront.net (CloudFront)"},
		}, "Amazon CloudFront", "DFW59-P6", "x-cache", CacheHit},
	} {
		t.Run(c.name, func(t *testing.T) {
			cdn := DetectCDN(pickHeaders(c.h))
			if cdn == nil || cdn.Provider != c.provider || cdn.POP != c.pop {
				t.Fatalf("DetectCDN = %+v, want %s %s", cdn, c.provider, c.pop)
			}
			p := &Probe{}
			probeCache(p, c.h)
			if p.CacheHeader != c.header || p.CacheClass != c.cacheClass {
				t.Fatalf("probeCache = %s %s, want %s %s", p.CacheHeader, p.CacheClass, c.header, c.cacheClass)
			}
		})
	}
	// A mixed list without Fastly headers stays unclassified, and so does a
	// Fastly list with a value Fastly does not document.
	p := &Probe{}
	probeCache(p, http.Header{"X-Cache": {"MISS, HIT"}})
	if p.CacheClass != CacheOther {
		t.Fatalf("non-Fastly mixed list: %s", p.CacheClass)
	}
	p = &Probe{}
	probeCache(p, http.Header{"X-Cache": {"MISS, PASS"}, "X-Served-By": {"cache-iah17279-IAH"}})
	if p.CacheClass != CacheOther {
		t.Fatalf("undocumented Fastly value: %s", p.CacheClass)
	}
}

// testServer serves a test file. cdn adds Cloudflare-style headers: the
// first cache probe (bytes=0-65535) is a MISS, later ones are HITs. Request times
// are recorded with atomics (the comparison must never overlap endpoints).
type testServer struct {
	srv         *httptest.Server
	first, last atomic.Int64 // unix nanos of the first and the last request
	requests    atomic.Int64
	fileHits    atomic.Int64
	sent        atomic.Int64
	fail        atomic.Bool
	delay       atomic.Int64 // per-chunk delay in microseconds (slow throughput)
}

func newTestServer(t *testing.T, cdn bool, size int64) *testServer {
	t.Helper()
	ts := &testServer{}
	ts.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UnixNano()
		ts.first.CompareAndSwap(0, now)
		ts.last.Store(now)
		ts.requests.Add(1)
		if ts.fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if cdn {
			w.Header().Set("CF-Ray", "8c1a2b3c4d5e6f70-FRA")
		}
		if r.URL.Path != "/test.bin" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		if cdn && r.Header.Get("Range") == "bytes=0-65535" {
			if ts.fileHits.Add(1) > 1 {
				w.Header().Set("CF-Cache-Status", "HIT")
			} else {
				w.Header().Set("CF-Cache-Status", "MISS")
			}
		}
		from, to := int64(0), size-1
		if rg := r.Header.Get("Range"); rg != "" {
			parts := strings.SplitN(strings.TrimPrefix(rg, "bytes="), "-", 2)
			from, _ = strconv.ParseInt(parts[0], 10, 64)
			if parts[1] != "" {
				to, _ = strconv.ParseInt(parts[1], 10, 64)
			}
			to = min(to, size-1)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, size))
			w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
			w.WriteHeader(http.StatusPartialContent)
		}
		buf := make([]byte, 16<<10)
		for n := to - from + 1; n > 0; {
			if d := ts.delay.Load(); d > 0 {
				time.Sleep(time.Duration(d) * time.Microsecond)
			}
			k := min(int64(len(buf)), n)
			m, err := w.Write(buf[:k])
			ts.sent.Add(int64(m))
			if err != nil {
				return
			}
			n -= int64(m)
		}
	}))
	t.Cleanup(ts.srv.Close)
	return ts
}

// endpoint inserts an endpoint directly (allow_private: the test servers
// are on loopback).
func (e *env) endpoint(t *testing.T, label, kind, url string, lim Limits) int64 {
	t.Helper()
	if err := lim.Normalize(); err != nil {
		t.Fatal(err)
	}
	res, err := e.db.W.Exec(`INSERT INTO diag_endpoints(server_id,label,kind,url,test_path,max_bytes,max_seconds,parallel,max_mbps,allow_private,created_at,updated_at)
		VALUES(?,?,?,?,'/test.bin',?,?,?,?,1,1,1)`, e.server, label, kind, url, lim.MaxBytes, lim.MaxSeconds, lim.Parallel, lim.MaxMbps)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

var smallLimits = Limits{MaxBytes: 1 << 20, MaxSeconds: 4, Parallel: 2, MaxMbps: 1000}

func TestComparisonSequentialBoundedAndStored(t *testing.T) {
	e := newEnv(t)
	e.s.opts.CompareCooldown = time.Hour
	cdn := newTestServer(t, true, 8<<20)
	origin := newTestServer(t, false, 8<<20)
	cid := e.endpoint(t, "Cloudflare", "cdn", cdn.srv.URL, smallLimits)
	oid := e.endpoint(t, "Origin", "origin", origin.srv.URL, smallLimits)
	g, err := e.s.CreateGroup(e.ctx, GroupInput{ServerID: e.server, Name: "Public paths", EndpointIDs: []int64{cid, oid}})
	if err != nil {
		t.Fatal(err)
	}
	sub := e.s.hub.Subscribe(4, func(ev events.Event) bool { return ev.Topic == events.TopicCDNComparison })
	defer sub.Close()

	c, err := e.s.RunComparison(e.ctx, g.ID, SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	// Sequential: every request to the CDN endpoint happened before the
	// first request to the origin.
	if cdn.last.Load() > origin.first.Load() {
		t.Fatal("the endpoints were tested in parallel")
	}
	if len(c.Endpoints) != 2 || c.Endpoints[0].Label != "Cloudflare" || !c.Sequential || c.ObservedFrom != ObservedFrom {
		t.Fatalf("comparison: %+v", c)
	}
	ce := c.Endpoints[0]
	if ce.CDN == nil || ce.CDN.Provider != "Cloudflare" || ce.CDN.POP != "FRA" {
		t.Fatalf("cdn: %+v", ce.CDN)
	}
	if ce.CacheVerdict != VerdictCachedOnRepeat || ce.Point.CacheFirst != CacheMiss || ce.Point.CacheSecond != CacheHit {
		t.Fatalf("cache: %s %+v", ce.CacheVerdict, ce.Point)
	}
	if c.Endpoints[1].CacheVerdict != VerdictNoHeaders {
		t.Fatalf("origin without cache headers: %s", c.Endpoints[1].CacheVerdict)
	}
	for _, x := range c.Endpoints {
		p := x.Point
		if !p.OK || p.TTFBMS == nil || p.RangeMS == nil || p.SingleMbps == nil || p.ParallelMbps == nil || p.Requests == 0 || p.FailedRequests != 0 {
			t.Fatalf("%s point: %+v", x.Label, p)
		}
	}
	// Caps: each endpoint stays within its own byte budget plus the
	// probes (at most 4 x 64 KiB), so the comparison stays within the sum.
	if max := 2 * (smallLimits.MaxBytes + 256<<10); c.BytesTotal > max {
		t.Fatalf("read %d bytes, cap %d", c.BytesTotal, max)
	}
	for _, s := range []*testServer{cdn, origin} {
		if s.sent.Load() > smallLimits.MaxBytes+256<<10+8<<20 {
			t.Fatalf("server sent %d bytes", s.sent.Load())
		}
	}
	codes := map[string]bool{}
	for _, f := range c.Findings {
		codes[f.Code] = true
	}
	if !codes["cache_hit"] {
		t.Fatalf("findings: %+v", c.Findings)
	}

	// Stored, listed, trended, published.
	got, err := e.s.GetComparison(e.ctx, c.ID)
	if err != nil || len(got.Endpoints) != 2 || got.GroupID != g.ID {
		t.Fatalf("stored: %+v %v", got, err)
	}
	list, _ := e.s.Comparisons(e.ctx, g.ID, 10, 0)
	if len(list) != 1 || len(list[0].Points) != 2 {
		t.Fatalf("list: %+v", list)
	}
	tr, _ := e.s.Trend(e.ctx, g.ID, 0, time.Now().Add(time.Hour).UnixMilli())
	if len(tr) != 2 || len(tr[0].Points) != 1 || tr[0].Points[0].SingleMbps == nil {
		t.Fatalf("trend: %+v", tr)
	}
	select {
	case ev := <-sub.C:
		ce, ok := ev.Data.(ComparisonEvent)
		if !ok || ce.GroupID != g.ID || ev.ServerID != e.server || len(ce.Runs) != 1 || len(ce.Runs[0].Points) != 2 || ce.Runs[0].Points[0].Kind != "cdn" {
			t.Fatalf("event: %+v", ev.Data)
		}
	default:
		t.Fatal("no comparison event")
	}

	// A second manual comparison within the cooldown is refused, as is one
	// while an endpoint of the group is being tested.
	if _, err := e.s.RunComparison(e.ctx, g.ID, SourceManual); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("cooldown: %v", err)
	}
	e.s.runMu.Lock()
	e.s.running[oid] = true
	e.s.runMu.Unlock()
	if _, err := e.s.RunComparison(e.ctx, g.ID, SourceScheduled); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy endpoint: %v", err)
	}
}

func TestComparisonFailureCountsAndPerGroupCap(t *testing.T) {
	e := newEnv(t)
	e.s.opts.ComparisonsPerGroup = 2
	cdn := newTestServer(t, true, 1<<20)
	origin := newTestServer(t, false, 1<<20)
	cdn.fail.Store(true)
	cid := e.endpoint(t, "CDN", "cdn", cdn.srv.URL, smallLimits)
	oid := e.endpoint(t, "Origin", "origin", origin.srv.URL, smallLimits)
	g, err := e.s.CreateGroup(e.ctx, GroupInput{ServerID: e.server, Name: "G", EndpointIDs: []int64{cid, oid}})
	if err != nil {
		t.Fatal(err)
	}
	var last *Comparison
	for i := 0; i < 3; i++ {
		e.s.lastCompare = map[int64]time.Time{}
		if last, err = e.s.RunComparison(e.ctx, g.ID, SourceScheduled); err != nil {
			t.Fatal(err)
		}
	}
	p := last.Endpoints[0].Point
	if p.FailedRequests == 0 || p.ErrorRate == nil || *p.ErrorRate == 0 {
		t.Fatalf("failed requests not counted: %+v", p)
	}
	if p.OK || len(last.Findings) == 0 || last.Findings[0].Code != "endpoint_failed" {
		t.Fatalf("findings: %+v", last.Findings)
	}
	for _, f := range last.Findings {
		if f.Code == "range_unsupported" || f.Code == "no_cache_headers" || f.Code == "http_errors" {
			t.Fatalf("finding %s for a failed endpoint", f.Code)
		}
	}
	var n int
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM diag_comparisons WHERE group_id=?`, g.ID).Scan(&n)
	if n != 2 {
		t.Fatalf("kept %d comparisons, cap 2", n)
	}
	// The stored history feeds degradation: the CDN failed while the origin
	// succeeded in every run.
	evs, err := e.s.RecentComparisons(e.ctx)
	if err != nil || len(evs) != 1 {
		t.Fatalf("recent: %+v %v", evs, err)
	}
	v := EvaluateCDN(evs[0].Runs, Criteria{Metric: MetricThroughput, SlowerPercent: 25, Runs: 2})
	if len(v) != 1 || !v[0].Degraded || v[0].Streak != 2 {
		t.Fatalf("verdict: %+v", v)
	}
}

func TestGroupValidationAndSchedule(t *testing.T) {
	e := newEnv(t)
	a := e.endpoint(t, "A", "cdn", "https://cdn.example.com", smallLimits)
	b := e.endpoint(t, "B", "origin", "https://origin.example.com", smallLimits)
	other, err := e.s.servers.Create(e.ctx, servers.Input{Name: "Other", Provider: providers.KindJellyfin, URL: "http://192.168.1.6:8096", APIKey: "k"}, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	res, _ := e.db.W.Exec(`INSERT INTO diag_endpoints(server_id,label,kind,url,max_bytes,max_seconds,parallel,max_mbps,created_at,updated_at) VALUES(?,'X','cdn','https://x.example.com',1048576,4,2,10,1,1)`, other)
	foreign, _ := res.LastInsertId()
	for _, in := range []GroupInput{
		{ServerID: e.server, Name: "", EndpointIDs: []int64{a, b}},
		{ServerID: e.server, Name: "one", EndpointIDs: []int64{a}},
		{ServerID: e.server, Name: "dup", EndpointIDs: []int64{a, a}},
		{ServerID: e.server, Name: "foreign", EndpointIDs: []int64{a, foreign}},
		{ServerID: e.server, Name: "sched", EndpointIDs: []int64{a, b}, ScheduleMinutes: 5},
		{ServerID: e.server, Name: "probes", EndpointIDs: []int64{a, b}, ProbeCheckIDs: []int64{1}},
	} {
		if _, err := e.s.CreateGroup(e.ctx, in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	g, err := e.s.CreateGroup(e.ctx, GroupInput{ServerID: e.server, Name: "ok", EndpointIDs: []int64{b, a}, ScheduleMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	if g.EndpointIDs[0] != b || g.NextRunAt == nil || *g.NextRunAt != e.now.Add(time.Hour).UnixMilli() {
		t.Fatalf("group: %+v", g)
	}
	// Deleting an endpoint removes it from the group; the group stays.
	if err := e.s.DeleteEndpoint(e.ctx, a); err != nil {
		t.Fatal(err)
	}
	g, _ = e.s.Group(e.ctx, g.ID)
	if len(g.EndpointIDs) != 1 {
		t.Fatalf("members after delete: %+v", g.EndpointIDs)
	}
}

func TestScheduledComparisonRuns(t *testing.T) {
	e := newEnv(t)
	cdn := newTestServer(t, true, 1<<20)
	origin := newTestServer(t, false, 1<<20)
	cid := e.endpoint(t, "CDN", "cdn", cdn.srv.URL, smallLimits)
	oid := e.endpoint(t, "Origin", "origin", origin.srv.URL, smallLimits)
	g, err := e.s.CreateGroup(e.ctx, GroupInput{ServerID: e.server, Name: "G", EndpointIDs: []int64{cid, oid}, ScheduleMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	e.s.runScheduled(e.ctx) // not due yet
	if cdn.requests.Load() != 0 {
		t.Fatal("ran before it was due")
	}
	e.now = e.now.Add(31 * time.Minute)
	e.s.runScheduled(e.ctx)
	list, _ := e.s.Comparisons(e.ctx, g.ID, 10, 0)
	if len(list) != 1 || list[0].Source != SourceScheduled {
		t.Fatalf("scheduled: %+v", list)
	}
	g, _ = e.s.Group(e.ctx, g.ID)
	if g.NextRunAt == nil || *g.NextRunAt != e.now.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("next run: %v", g.NextRunAt)
	}
	before := cdn.requests.Load()
	e.s.runScheduled(e.ctx) // just ran: not due again
	if cdn.requests.Load() != before {
		t.Fatal("ran twice in one interval")
	}
}
