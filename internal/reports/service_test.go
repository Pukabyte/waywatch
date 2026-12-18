package reports

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// ---------------------------------------------------------------- fakes

type fakeRecent struct {
	items []providers.MediaItem
	err   error
}

func (f *fakeRecent) Kind() providers.Kind { return providers.KindJellyfin }
func (f *fakeRecent) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{}, nil
}
func (f *fakeRecent) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	return nil, nil
}
func (f *fakeRecent) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (f *fakeRecent) RecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	if f.err != nil {
		return nil, f.err
	}
	if len(f.items) > limit {
		return f.items[:limit], nil
	}
	return f.items, nil
}

type fakeSource map[int64]providers.Provider

func (f fakeSource) Provider(id int64) (providers.Provider, error) {
	if p, ok := f[id]; ok {
		return p, nil
	}
	return nil, errors.New("server is not connected")
}

type hook struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies [][]byte
	status int
}

func newHook(t *testing.T) *hook {
	h := &hook{status: 200}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.bodies = append(h.bodies, b)
		st := h.status
		h.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hook) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.bodies)
}

// ---------------------------------------------------------------- harness

type harness struct {
	t      *testing.T
	ctx    context.Context
	db     *database.DB
	svc    *Service
	notify *notify.Service
	srv    *servers.Store
	home   int64
	other  int64
	now    time.Time
	src    fakeSource
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := servers.NewStore(db, box)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	caps := providers.Capabilities{providers.CapRecentlyAdded: {Support: providers.SupportNative}}
	add := func(name string, c providers.Capabilities) int64 {
		id, err := st.Create(ctx, servers.Input{Name: name, Provider: providers.KindJellyfin, URL: "http://192.168.1.5:8096", APIKey: "k"}, nil, c)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	h := &harness{t: t, ctx: ctx, db: db, srv: st, now: time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC), src: fakeSource{}}
	h.home = add("Home <b>", caps)
	h.other = add("Other", providers.Capabilities{providers.CapRecentlyAdded: {Support: providers.SupportUnavailable, Note: "Needs an admin key."}})
	h.notify = notify.NewService(db, box, events.NewHub(), st, log, notify.Options{TLSCheckDelay: -1, BackoffBase: time.Millisecond, BackoffMax: 2 * time.Millisecond})
	h.svc = New(db, analytics.New(db), st, h.src, h.notify, log, Options{Tick: time.Hour})
	h.svc.now = func() time.Time { return h.now }
	return h
}

func (h *harness) play(server int64, at time.Time, user, title, series, typ, method string, watched int64) {
	h.t.Helper()
	if _, err := h.db.W.Exec(`INSERT OR IGNORE INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,?,?,0,0)`, server, user, user); err != nil {
		h.t.Fatal(err)
	}
	_, err := h.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,title,series_title,item_type,user_name,client,device_name,item_remote_id,est_bytes,transcode_reasons,source_width,source_height)
		VALUES(?,(SELECT id FROM media_users WHERE server_id=? AND remote_id=?),?,?,?,?,?,'ended','completed',?,?,?,?,'Web','TV',?,?,?,1920,1080)`, server, server, user, at.UnixMilli(), at.Add(time.Hour).UnixMilli(), at.Add(time.Hour).UnixMilli(),
		watched, method, title, series, typ, user, title, watched/1000*1_000_000, `["ContainerBitrateExceedsLimit"]`)
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) check(server int64, at time.Time, ok bool) {
	h.t.Helper()
	var lat any
	if ok {
		lat = 40
	}
	if _, err := h.db.W.Exec(`INSERT INTO server_checks(server_id,ts,ok,latency_ms,error) VALUES(?,?,?,?,'')`, server, at.UnixMilli(), ok, lat); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) webhookChannel(url string) int64 {
	h.t.Helper()
	id, err := h.notify.Store.CreateChannel(h.ctx, notify.ChannelInput{Name: "hook", Kind: notify.KindWebhook, Config: []byte(`{}`), Secret: map[string]string{"url": url}})
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func allSections() []Section {
	out := make([]Section, len(Sections))
	for i, s := range Sections {
		out[i] = s.ID
	}
	return out
}

// seed adds plays in the previous week (Mon 7 – Sun 13 Dec 2026, UTC) and
// one in the week before.
func (h *harness) seed() {
	day := func(d, hour int) time.Time { return time.Date(2026, 12, d, hour, 0, 0, 0, time.UTC) }
	h.play(h.home, day(7, 20), "alice", "Film <script>alert(1)</script>", "", "movie", "direct_play", 2*3600000)
	h.play(h.home, day(8, 21), "alice", "Film <script>alert(1)</script>", "", "movie", "transcode", 3600000)
	h.play(h.home, day(9, 19), "=bob", "Pilot", "Show & Co", "episode", "transcode", 1800000)
	h.play(h.other, day(10, 18), "carol", "Other Film", "", "movie", "direct_stream", 3600000)
	h.play(h.home, day(2, 18), "alice", "Old", "", "movie", "direct_play", 3600000) // previous week
	h.check(h.home, day(8, 0), true)
	h.check(h.home, day(8, 1), false)
	h.check(h.other, day(8, 0), true)
	ep := func(n int) *int { return &n }
	h.src[h.home] = &fakeRecent{items: []providers.MediaItem{
		{Title: "Today", Type: providers.ItemMovie, AddedAt: day(14, 7)}, // after the period
		{Title: "New Movie", Type: providers.ItemMovie, Year: ep(2026), AddedAt: day(12, 10)},
		{Title: "Ep 2", SeriesTitle: "Series A", Type: providers.ItemEpisode, SeasonNumber: ep(1), EpisodeNumber: ep(2), AddedAt: day(11, 10)},
		{Title: "Ep 1", SeriesTitle: "Series A", Type: providers.ItemEpisode, SeasonNumber: ep(1), EpisodeNumber: ep(1), AddedAt: day(10, 10)},
		{Title: "Too old", Type: providers.ItemMovie, AddedAt: day(1, 10)},
	}}
}

// ---------------------------------------------------------------- tests

func TestBuildAllSectionsWithRealData(t *testing.T) {
	h := newHarness(t)
	h.seed()
	off := false
	in := Input{Name: "Weekly", Enabled: &off, Sections: allSections(), Schedule: Schedule{Frequency: Weekly, Timezone: "UTC"}, Branding: Branding{ShowLogo: true}}
	p, err := h.svc.CurrentPeriod(in)
	if err != nil {
		t.Fatal(err)
	}
	if !p.From.Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("period %+v", p)
	}
	d, err := h.svc.Build(h.ctx, in, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary.Plays != 4 || d.Summary.Previous.Plays != 1 || d.Summary.UniqueUsers != 3 {
		t.Fatalf("summary = %+v", d.Summary)
	}
	if d.Summary.PeakConcurrent != 1 {
		t.Fatalf("peak = %d", d.Summary.PeakConcurrent)
	}
	if len(d.Trend.Points) != 7 || d.Trend.Points[0].Plays != 1 {
		t.Fatalf("trend = %+v", d.Trend)
	}
	if len(d.TopMovies.Items) != 2 || d.TopMovies.Items[0].Plays != 2 || d.TopMovies.Items[0].ServerName != "Home <b>" {
		t.Fatalf("top movies = %+v", d.TopMovies)
	}
	if len(d.TopShows.Items) != 1 || d.TopShows.Items[0].Title != "Show & Co" {
		t.Fatalf("top shows = %+v", d.TopShows)
	}
	if d.TopUsers.Items[0].Label != "alice" || d.TopUsers.Items[0].Plays != 2 {
		t.Fatalf("top users = %+v", d.TopUsers)
	}
	if d.Quality.Transcode != 2 || d.Quality.DirectPlay != 1 || d.Quality.DirectStream != 1 || len(d.Quality.TranscodeReasons) != 1 {
		t.Fatalf("quality = %+v", d.Quality)
	}
	if d.Bandwidth.EstBytes == 0 || len(d.Bandwidth.PerServer) != 2 || !d.Bandwidth.Estimated {
		t.Fatalf("bandwidth = %+v", d.Bandwidth)
	}
	if len(d.Availability.Servers) != 2 || d.Availability.Servers[0].Checks != 2 || *d.Availability.Servers[0].UptimePct != 50 {
		t.Fatalf("availability = %+v", d.Availability.Servers)
	}
	rs := d.Recent.Servers
	if len(rs) != 2 || !rs[0].Available || rs[0].Total != 3 || rs[0].MovieCount != 1 || rs[0].EpisodeCount != 2 || len(rs[0].Shows) != 1 ||
		rs[0].Shows[0].Episodes != 2 || strings.Join(rs[0].Shows[0].Labels, ",") != "S01E01,S01E02" {
		t.Fatalf("recent home = %+v", rs[0])
	}
	if rs[1].Available || !strings.Contains(rs[1].Reason, "Needs an admin key") {
		t.Fatalf("recent other = %+v", rs[1])
	}

	// HTML: escaped, self-contained, no scripts or remote resources.
	html, err := RenderHTML(d, LogoDataURI)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(html)
	for _, bad := range []string{"<script", "http://", "https://", "<link", "@import", "javascript:", "<b>"} {
		if strings.Contains(lower, bad) {
			t.Fatalf("HTML contains %q", bad)
		}
	}
	for _, want := range []string{"Film &lt;script&gt;alert(1)&lt;/script&gt;", "Home &lt;b&gt;", "data:image/png;base64,", "Show &amp; Co", "Estimated bandwidth", "Series A"} {
		if !strings.Contains(html, want) {
			t.Fatalf("HTML lacks %q", want)
		}
	}
	cid, _ := RenderHTML(d, LogoCID)
	if !strings.Contains(cid, `src="cid:logo@waywatch"`) || strings.Contains(cid, "data:image") {
		t.Fatal("email HTML must reference the inline logo")
	}
	d.Branding.ShowLogo = false
	if noLogo, _ := RenderHTML(d, LogoDataURI); strings.Contains(noLogo, "<img") {
		t.Fatal("logo shown although disabled")
	}

	// CSV: one long table, formula injection neutralized.
	var buf bytes.Buffer
	if err := RenderCSV(&buf, d); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != "section,rank,label,metric,value" {
		t.Fatalf("header %v", rows[0])
	}
	foundBob := false
	for _, r := range rows {
		if r[0] == "top_users" && strings.Contains(r[2], "bob") {
			foundBob = r[2] == "'=bob"
		}
	}
	if !foundBob {
		t.Fatal("user =bob not neutralized in CSV")
	}

	// JSON round trip.
	buf.Reset()
	if err := RenderJSON(&buf, d); err != nil {
		t.Fatal(err)
	}
	var back Data
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil || back.Version != DataVersion || back.Summary.Plays != 4 {
		t.Fatalf("json: %v %+v", err, back.Summary)
	}

	lead, text, fields := RenderSummary(d)
	if !strings.Contains(lead, "Mon 7 Dec – Sun 13 Dec 2026") || !strings.Contains(text, "Plays: 4") || len(fields) == 0 {
		t.Fatalf("summary lead=%q text=%q", lead, text)
	}
}

func TestBuildRespectsServerFilterAndCallerScope(t *testing.T) {
	h := newHarness(t)
	h.seed()
	off := false
	in := Input{Name: "x", Enabled: &off, Sections: []Section{SecSummary}, ServerIDs: []int64{h.other}, Schedule: Schedule{Frequency: Weekly}}
	p, _ := h.svc.CurrentPeriod(in)
	d, err := h.svc.Build(h.ctx, in, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary.Plays != 1 || len(d.Servers) != 1 || d.Servers[0].Name != "Other" {
		t.Fatalf("filtered = %+v servers=%+v", d.Summary, d.Servers)
	}
	// A caller limited to Home sees nothing of a report for Other.
	d, err = h.svc.Build(h.ctx, in, p, []int64{h.home})
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary.Plays != 0 || len(d.Servers) != 0 {
		t.Fatalf("scoped = %+v", d.Summary)
	}
	// Every server, limited by the caller's scope.
	in.ServerIDs = nil
	d, _ = h.svc.Build(h.ctx, in, p, []int64{h.home})
	if d.Summary.Plays != 3 {
		t.Fatalf("scoped all = %+v", d.Summary)
	}
}

func TestRecentlyAddedPartialAndErrors(t *testing.T) {
	h := newHarness(t)
	var items []providers.MediaItem
	for i := 0; i < recentFetchLimit+10; i++ {
		items = append(items, providers.MediaItem{Title: "m", Type: providers.ItemMovie, AddedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)})
	}
	h.src[h.home] = &fakeRecent{items: items}
	off := false
	in := Input{Name: "x", Enabled: &off, Sections: []Section{SecRecentlyAdded}, ServerIDs: []int64{h.home}, Schedule: Schedule{Frequency: Weekly}}
	p, _ := h.svc.CurrentPeriod(in)
	d, err := h.svc.Build(h.ctx, in, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	rs := d.Recent.Servers[0]
	if !rs.Partial || rs.Total != recentFetchLimit || len(rs.Movies) != maxRecentListed {
		t.Fatalf("partial = %+v", rs)
	}
	html, _ := RenderHTML(d, LogoDataURI)
	if !strings.Contains(html, "only the newest 200 items were checked") {
		t.Fatal("partial note missing")
	}
	h.src[h.home] = &fakeRecent{err: &providers.Error{Kind: providers.ErrUnauthorized, Hint: "The API key lacks admin rights."}}
	d, _ = h.svc.Build(h.ctx, in, p, nil)
	if rs := d.Recent.Servers[0]; rs.Available || !strings.Contains(rs.Reason, "lacks admin rights") {
		t.Fatalf("error = %+v", rs)
	}
	delete(h.src, h.home)
	d, _ = h.svc.Build(h.ctx, in, p, nil)
	if rs := d.Recent.Servers[0]; rs.Available || !strings.Contains(rs.Reason, "not connected") {
		t.Fatalf("disconnected = %+v", rs)
	}
}

type fakeTracked struct {
	items []providers.MediaItem
	ok    bool
	from  time.Time
}

func (f *fakeTracked) AddedBetween(_ context.Context, _ int64, from, _ time.Time, _ int) ([]providers.MediaItem, bool, error) {
	f.from = from
	return f.items, f.ok, nil
}

func TestRecentlyAddedUsesTrackedItemsWhenSynced(t *testing.T) {
	h := newHarness(t)
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	h.src[h.home] = &fakeRecent{items: []providers.MediaItem{{Title: "From server", Type: providers.ItemMovie, AddedAt: at}}}
	tr := &fakeTracked{items: []providers.MediaItem{{Title: "Tracked", Type: providers.ItemMovie, AddedAt: at}}}
	h.svc.UseLibrary(tr)
	off := false
	in := Input{Name: "x", Enabled: &off, Sections: []Section{SecRecentlyAdded}, ServerIDs: []int64{h.home}, Schedule: Schedule{Frequency: Weekly}}
	p, _ := h.svc.CurrentPeriod(in)
	// No complete sync yet: the server's own list.
	d, err := h.svc.Build(h.ctx, in, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rs := d.Recent.Servers[0]; rs.Tracked || rs.Movies[0].Title != "From server" {
		t.Fatalf("fallback = %+v", rs)
	}
	tr.ok = true
	d, _ = h.svc.Build(h.ctx, in, p, nil)
	if rs := d.Recent.Servers[0]; !rs.Tracked || !rs.Available || rs.Movies[0].Title != "Tracked" || rs.Partial || !tr.from.Equal(p.From) {
		t.Fatalf("tracked = %+v", rs)
	}
	// Tracked lists work for servers without the recently added capability.
	in.ServerIDs = []int64{h.other}
	d, _ = h.svc.Build(h.ctx, in, p, nil)
	if rs := d.Recent.Servers[0]; !rs.Tracked || !rs.Available {
		t.Fatalf("other = %+v", rs)
	}
}

func TestCreateSendNowAndHistory(t *testing.T) {
	h := newHarness(t)
	h.seed()
	hk := newHook(t)
	ch := h.webhookChannel(hk.srv.URL + "/report")
	in := Input{Name: "Weekly", Sections: []Section{SecSummary, SecTopMovies}, Schedule: Schedule{Frequency: Weekly, Time: "08:00", Weekday: 1, Timezone: "UTC"}, ChannelIDs: []int64{ch}}
	r, err := h.svc.Create(h.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	// Created on Monday 14 Dec 08:00: the next Monday 08:00 is a week later.
	if r.NextRunAt == nil || *r.NextRunAt != time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("next run = %v", r.NextRunAt)
	}
	if len(r.Channels) != 1 || r.Channels[0].Name != "hook" {
		t.Fatalf("channels = %+v", r.Channels)
	}
	if _, err := h.svc.Create(h.ctx, Input{Name: "bad", Sections: []Section{SecSummary}, ChannelIDs: []int64{999}}); err == nil {
		t.Fatal("unknown channel accepted")
	}
	run, err := h.svc.SendNow(h.ctx, r.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunSent || run.Trigger != TriggerManual || run.Actor != "admin" || len(run.Deliveries) != 1 || !run.Deliveries[0].OK || run.DurationMS == nil {
		t.Fatalf("run = %+v", run)
	}
	if hk.count() != 1 {
		t.Fatalf("webhook calls = %d", hk.count())
	}
	var body struct {
		Trigger string `json:"trigger"`
		Title   string `json:"title"`
		Data    struct {
			Report Data `json:"report"`
		} `json:"data"`
	}
	hk.mu.Lock()
	_ = json.Unmarshal(hk.bodies[0], &body)
	hk.mu.Unlock()
	if body.Trigger != MessageKind || !strings.Contains(body.Title, "Weekly") || body.Data.Report.Summary == nil || body.Data.Report.Summary.Plays != 4 {
		t.Fatalf("webhook body = %+v", body)
	}
	// A failing channel makes the run fail, with the reason recorded.
	hk.mu.Lock()
	hk.status = 500
	hk.mu.Unlock()
	run, _ = h.svc.SendNow(h.ctx, r.ID, "admin")
	if run.Status != RunFailed || run.Deliveries[0].OK || !strings.Contains(run.Deliveries[0].Error, "HTTP 500") {
		t.Fatalf("failed run = %+v", run)
	}
	runs, err := h.svc.Runs(h.ctx, r.ID, 0, 10)
	if err != nil || len(runs) != 2 || runs[0].Status != RunFailed {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	got, _ := h.svc.Get(h.ctx, r.ID)
	if got.LastRun == nil || got.LastRun.ID != runs[0].ID {
		t.Fatalf("last run = %+v", got.LastRun)
	}
	// Downloads for a past run use that run's period.
	d, err := h.svc.BuildReport(h.ctx, got, runs[1], nil)
	if err != nil || d.Period.From.UnixMilli() != runs[1].RangeFrom {
		t.Fatalf("run period: %v %+v", err, d.Period)
	}
	if err := h.svc.Delete(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Runs(h.ctx, r.ID, 0, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("runs after delete: %v", err)
	}
}

func TestSchedulerRunsDueAndSkipsMissed(t *testing.T) {
	h := newHarness(t)
	hk := newHook(t)
	ch := h.webhookChannel(hk.srv.URL + "/report")
	r, err := h.svc.Create(h.ctx, Input{Name: "Daily", Sections: []Section{SecSummary}, Schedule: Schedule{Frequency: Daily, Time: "09:00", Timezone: "UTC"}, ChannelIDs: []int64{ch}})
	if err != nil {
		t.Fatal(err)
	}
	// Not due yet.
	h.svc.checkDue(h.ctx)
	h.svc.Wait()
	if hk.count() != 0 {
		t.Fatal("ran before it was due")
	}
	// Due: 09:00:20.
	h.now = time.Date(2026, 12, 14, 9, 0, 20, 0, time.UTC)
	h.svc.checkDue(h.ctx)
	h.svc.Wait()
	runs, _ := h.svc.Runs(h.ctx, r.ID, 0, 10)
	if hk.count() != 1 || len(runs) != 1 || runs[0].Status != RunSent || runs[0].Trigger != TriggerSchedule ||
		runs[0].RangeFrom != time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC).UnixMilli() || *runs[0].ScheduledAt != time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("scheduled run = %+v (calls %d)", runs, hk.count())
	}
	got, _ := h.svc.Get(h.ctx, r.ID)
	if *got.NextRunAt != time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("next = %d", *got.NextRunAt)
	}
	// Waywatch was down for two days: the missed run is recorded as skipped.
	h.now = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h.svc.checkDue(h.ctx)
	h.svc.Wait()
	runs, _ = h.svc.Runs(h.ctx, r.ID, 0, 10)
	if hk.count() != 1 || runs[0].Status != RunSkipped || !strings.Contains(runs[0].Error, "not running") {
		t.Fatalf("missed run = %+v", runs[0])
	}
	got, _ = h.svc.Get(h.ctx, r.ID)
	if *got.NextRunAt != time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("next after skip = %d", *got.NextRunAt)
	}
	// Turning the schedule off clears the next run.
	off := false
	in := got.input()
	in.Enabled = &off
	upd, err := h.svc.Update(h.ctx, r.ID, in)
	if err != nil || upd.NextRunAt != nil || upd.Enabled {
		t.Fatalf("disabled: %v %+v", err, upd)
	}
}

func TestRunHistoryIsBounded(t *testing.T) {
	h := newHarness(t)
	off := false
	r, err := h.svc.Create(h.ctx, Input{Name: "x", Enabled: &off, Sections: []Section{SecSummary}})
	if err != nil {
		t.Fatal(err)
	}
	p := PeriodFor(PreviousDay, h.now, time.UTC)
	for i := 0; i < runsPerReport+15; i++ {
		h.svc.skip(h.ctx, r, p, h.now.UnixMilli())
	}
	var n int
	_ = h.db.R.QueryRow(`SELECT COUNT(*) FROM report_runs WHERE report_id=?`, r.ID).Scan(&n)
	if n != runsPerReport {
		t.Fatalf("runs kept = %d", n)
	}
	// The age limit is the report_runs retention policy, 180 days by default.
	pol, ok := retention.Lookup("report_runs")
	if !ok || pol.DefaultDays != 180 || pol.Fixed {
		t.Fatalf("report_runs policy = %+v, registered %v", pol, ok)
	}
	cutoff := h.now.Add(-180 * 24 * time.Hour).UnixMilli()
	if _, err := h.db.W.Exec(`UPDATE report_runs SET started_at=? WHERE id IN (SELECT id FROM report_runs ORDER BY id LIMIT 60)`, cutoff-1); err != nil {
		t.Fatal(err)
	}
	if due, err := pol.Count(h.ctx, h.db.R, cutoff); err != nil || due != 60 {
		t.Fatalf("due = %d, %v", due, err)
	}
	if pruned, err := pol.Prune(h.ctx, h.db.W, cutoff, 1000); err != nil || pruned != 60 {
		t.Fatalf("pruned = %d, %v", pruned, err)
	}
	_ = h.db.R.QueryRow(`SELECT COUNT(*) FROM report_runs`).Scan(&n)
	if n != runsPerReport-60 {
		t.Fatalf("runs after age prune = %d", n)
	}
}

func TestStartAbandonsInterruptedRuns(t *testing.T) {
	h := newHarness(t)
	off := false
	r, _ := h.svc.Create(h.ctx, Input{Name: "x", Enabled: &off, Sections: []Section{SecSummary}})
	if _, err := h.svc.st.startRun(h.ctx, &Run{ReportID: r.ID, Trigger: TriggerSchedule, Status: RunRunning, StartedAt: 1, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	if err := h.svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	h.svc.Wait()
	runs, _ := h.svc.Runs(h.ctx, r.ID, 0, 5)
	if runs[0].Status != RunFailed || !strings.Contains(runs[0].Error, "stopped") {
		t.Fatalf("run = %+v", runs[0])
	}
}
