package incidents

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

type harness struct {
	t      *testing.T
	ctx    context.Context
	db     *database.DB
	srv    *servers.Store
	s      *Service
	hub    *events.Hub
	now    time.Time
	server int64
	other  int64
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := servers.NewStore(db, box)
	add := func(name, url string) int64 {
		id, err := st.Create(ctx, servers.Input{Name: name, Provider: providers.KindJellyfin, URL: url, APIKey: "k"}, nil, providers.Capabilities{})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	h := &harness{t: t, ctx: ctx, db: db, srv: st, hub: events.NewHub(), now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	h.server = add("nas-basement", "http://192.168.1.5:8096")
	h.other = add("seedbox", "https://media.internal.example:8920")
	h.s = NewService(db, h.hub, st, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	h.s.now = func() time.Time { return h.now }
	return h
}

func (h *harness) status(server int64, status, msg string) {
	h.s.handle(h.ctx, events.Event{Topic: events.TopicServerStatus, ServerID: server, At: h.now, Data: map[string]any{"status": status, "message": msg}})
}

func (h *harness) advance(d time.Duration) {
	h.now = h.now.Add(d)
	h.s.tick(h.ctx)
}

func (h *harness) list(status string) []*Incident {
	h.t.Helper()
	l, err := h.s.Store.List(h.ctx, Filter{Status: status}, h.now.UnixMilli())
	if err != nil {
		h.t.Fatal(err)
	}
	return l
}

func (h *harness) get(id int64) *Incident {
	h.t.Helper()
	in, err := h.s.Store.Get(h.ctx, id, h.now.UnixMilli())
	if err != nil {
		h.t.Fatal(err)
	}
	return in
}

func TestAutomaticIncidentOpensAfterDelayAndResolves(t *testing.T) {
	h := newHarness(t)
	h.status(h.server, "degraded", "timeout") // one failed poll: ignored
	h.status(h.server, "online", "")
	start := h.now
	h.status(h.server, "offline", "dial tcp 192.168.1.5:8096: connection refused")
	h.advance(time.Minute)
	if n := len(h.list("")); n != 0 {
		t.Fatalf("opened before the delay: %d", n)
	}
	h.advance(90 * time.Second)
	open := h.list(StatusOpen)
	if len(open) != 1 {
		t.Fatalf("open incidents: %d", len(open))
	}
	in := h.get(open[0].ID)
	if in.Origin != OriginAutomatic || in.Source != SourceWaywatch || in.StartedAt != start.UnixMilli() || len(in.ServerIDs) != 1 || in.ServerIDs[0] != h.server {
		t.Fatalf("incident: %+v", in)
	}
	if !strings.Contains(in.Title, "nas-basement") {
		t.Fatalf("title %q", in.Title)
	}
	ev := in.Updates[0].Evidence
	if in.Updates[0].Kind != UpdOpened || ev["last_error"] == nil || ev["observed_from"] != "Waywatch host" {
		t.Fatalf("evidence: %+v", in.Updates[0])
	}
	if in.Public {
		t.Fatal("automatic incidents must not be public unless configured")
	}

	h.now = h.now.Add(3 * time.Minute)
	recovered := h.now
	h.status(h.server, "online", "")
	in = h.get(open[0].ID)
	if in.Status != StatusResolved || *in.ResolvedAt != recovered.UnixMilli() || in.DurationMS != recovered.Sub(start).Milliseconds() {
		t.Fatalf("resolved: %+v", in)
	}
	if last := in.Updates[len(in.Updates)-1]; last.Kind != UpdRecovered {
		t.Fatalf("last update %+v", last)
	}
}

func TestShortOutageOpensNothing(t *testing.T) {
	h := newHarness(t)
	h.status(h.server, "offline", "x")
	h.advance(time.Minute)
	h.status(h.server, "online", "")
	h.advance(10 * time.Minute)
	if n := len(h.list("")); n != 0 {
		t.Fatalf("incidents: %d", n)
	}
}

func TestFlappingReopensSameIncident(t *testing.T) {
	h := newHarness(t)
	h.status(h.server, "offline", "x")
	h.advance(3 * time.Minute)
	h.status(h.server, "online", "")
	// Fails again five minutes later: same incident, reopened.
	h.now = h.now.Add(5 * time.Minute)
	h.status(h.server, "offline", "x")
	h.advance(3 * time.Minute)
	all := h.list("")
	if len(all) != 1 || all[0].Status != StatusOpen || all[0].ReopenCount != 1 {
		t.Fatalf("after flap: %+v", all)
	}
	h.status(h.server, "online", "")
	// A failure an hour later is a new incident.
	h.now = h.now.Add(time.Hour)
	h.status(h.server, "offline", "x")
	h.advance(3 * time.Minute)
	if all := h.list(""); len(all) != 2 {
		t.Fatalf("expected a second incident, got %d", len(all))
	}
}

func TestMaintenanceSuppressesAutomaticIncidents(t *testing.T) {
	h := newHarness(t)
	ids := []int64{h.server}
	w, err := h.s.CreateWindow(h.ctx, WindowInput{Title: "Disk swap", StartsAt: h.now.Add(-time.Minute).UnixMilli(), EndsAt: h.now.Add(30 * time.Minute).UnixMilli(), ServerIDs: &ids}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !h.s.InMaintenance(h.server, h.now) || h.s.InMaintenance(h.other, h.now) {
		t.Fatal("InMaintenance")
	}
	h.status(h.server, "offline", "x")
	h.status(h.other, "offline", "y")
	h.advance(10 * time.Minute)
	open := h.list(StatusOpen)
	if len(open) != 1 || open[0].ServerIDs[0] != h.other {
		t.Fatalf("only the other server should have an incident: %+v", open)
	}
	// Still down when the window ends: the incident starts at the window end.
	h.advance(25 * time.Minute)
	open = h.list(StatusOpen)
	if len(open) != 2 {
		t.Fatalf("open after maintenance: %d", len(open))
	}
	for _, in := range open {
		if in.ServerIDs[0] == h.server && in.StartedAt != w.EndsAt {
			t.Fatalf("started_at %d, window end %d", in.StartedAt, w.EndsAt)
		}
	}
}

func TestProbeObservationsAreSeparateSubjects(t *testing.T) {
	h := newHarness(t)
	o := Observation{ServerID: h.server, Source: "probe:fra-1", Region: "eu-central", At: h.now, Down: true, Detail: "timeout"}
	h.s.handle(h.ctx, events.Event{Topic: events.TopicAvailability, Data: o})
	// The reserved source is ignored from the hub.
	h.s.handle(h.ctx, events.Event{Topic: events.TopicAvailability, Data: Observation{ServerID: h.server, Source: SourceWaywatch, At: h.now, Down: true}})
	h.advance(3 * time.Minute)
	open := h.list(StatusOpen)
	if len(open) != 1 || open[0].Source != "probe:fra-1" || open[0].Region != "eu-central" || !strings.Contains(open[0].Title, "eu-central") {
		t.Fatalf("probe incident: %+v", open)
	}
	// Waywatch's own polls recovering does not resolve the regional one.
	h.status(h.server, "online", "")
	if n := len(h.list(StatusOpen)); n != 1 {
		t.Fatal("regional incident resolved by another source")
	}
	o.Down, o.At = false, h.now
	h.s.handle(h.ctx, events.Event{Topic: events.TopicAvailability, Data: o})
	if n := len(h.list(StatusOpen)); n != 0 {
		t.Fatal("regional incident not resolved")
	}
	if h.s.Report(Observation{ServerID: h.server, Source: SourceWaywatch, At: h.now}) {
		t.Fatal("Report accepted the reserved source")
	}
}

func TestReconcileAfterRestart(t *testing.T) {
	h := newHarness(t)
	h.status(h.server, "offline", "x")
	h.advance(3 * time.Minute)
	id := h.list(StatusOpen)[0].ID
	// Restart while the server came back: the stored status is online.
	h.now = h.now.Add(10 * time.Minute)
	if _, err := h.srv.SetStatus(h.ctx, h.server, "online", "", time.Millisecond, true); err != nil {
		t.Fatal(err)
	}
	s2 := NewService(h.db, h.hub, h.srv, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	s2.now = func() time.Time { return h.now }
	if err := s2.reconcile(h.ctx); err != nil {
		t.Fatal(err)
	}
	if in := h.get(id); in.Status != StatusResolved {
		t.Fatalf("not resolved on restart: %+v", in)
	}
}

func TestManualIncidentLifecycleAndValidation(t *testing.T) {
	h := newHarness(t)
	if _, err := h.s.CreateManual(h.ctx, CreateInput{Title: " "}, "admin"); err == nil {
		t.Fatal("empty title accepted")
	}
	if _, err := h.s.CreateManual(h.ctx, CreateInput{Title: "x", ServerIDs: []int64{999}}, "admin"); err == nil {
		t.Fatal("unknown server accepted")
	}
	in, err := h.s.CreateManual(h.ctx, CreateInput{Title: "Slow remote streams", Severity: SevMinor, ServerIDs: []int64{h.server}, Body: "Investigating"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if in.Origin != OriginManual || len(in.Updates) != 1 {
		t.Fatalf("%+v", in)
	}
	if _, err := h.s.AddNote(h.ctx, in.ID, NoteInput{Body: ""}, "admin"); err == nil {
		t.Fatal("empty note accepted")
	}
	in, err = h.s.AddNote(h.ctx, in.ID, NoteInput{Body: "ISP fixed a route", Public: true, Resolve: true}, "admin")
	if err != nil || in.Status != StatusResolved || in.ResolvedAt == nil {
		t.Fatalf("resolve: %+v %v", in, err)
	}
	if _, err := h.s.AddNote(h.ctx, in.ID, NoteInput{Resolve: true}, "admin"); err == nil {
		t.Fatal("resolved twice")
	}
	in, err = h.s.AddNote(h.ctx, in.ID, NoteInput{Reopen: true}, "admin")
	if err != nil || in.Status != StatusOpen || in.ReopenCount != 1 {
		t.Fatalf("reopen: %+v %v", in, err)
	}
	sev := "catastrophic"
	if _, err := h.s.UpdateIncident(h.ctx, in.ID, Patch{Severity: &sev}); err == nil {
		t.Fatal("bad severity accepted")
	}
	if err := h.s.DeleteIncident(h.ctx, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Store.Get(h.ctx, in.ID, 0); err != ErrNotFound {
		t.Fatalf("after delete: %v", err)
	}
}

func TestComputeSpan(t *testing.T) {
	// Checks every minute from 0 to 9 min; 3-5 failed. Gap cap 5 min.
	var cs []check
	for i := int64(0); i < 10; i++ {
		cs = append(cs, check{ts: i * 60_000, ok: i < 3 || i > 5})
	}
	sp := computeSpan(nil, cs, 0, 20*60_000, 5*60_000, nil)
	// 0..9 min: 6 ok minutes (0,1,2,6,7,8) + last check covers 5 more min -> up 11 min, down 3 min.
	if sp.UpMS != 11*60_000 || sp.DownMS != 3*60_000 || sp.Checks != 10 || sp.Failed != 3 {
		t.Fatalf("span %+v", sp)
	}
	sp.finish(20 * 60_000)
	if sp.NoDataMS != 6*60_000 || sp.UptimePct == nil || *sp.UptimePct < 78 || *sp.UptimePct > 79 {
		t.Fatalf("finish %+v %v", sp, *sp.UptimePct)
	}
	// Maintenance covering the failed minutes removes them from uptime.
	sp = computeSpan(nil, cs, 0, 10*60_000, 5*60_000, []interval{{3 * 60_000, 6 * 60_000}})
	sp.finish(10 * 60_000)
	if sp.DownMS != 0 || sp.MaintenanceMS != 3*60_000 || *sp.UptimePct != 100 {
		t.Fatalf("maintenance %+v", sp)
	}
	// The previous check carries into the range.
	prev := check{ts: -60_000, ok: false}
	sp = computeSpan(&prev, nil, 0, 10*60_000, 5*60_000, nil)
	if sp.DownMS != 4*60_000 || sp.Checks != 0 {
		t.Fatalf("prev %+v", sp)
	}
}

func TestServerUptimeFromChecksAndRollups(t *testing.T) {
	h := newHarness(t)
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	// One check per minute for the first 12 hours of the day; one hour failed.
	for i := 0; i < 12*60; i++ {
		ts := day.Add(time.Duration(i) * time.Minute).UnixMilli()
		ok := i < 5*60 || i >= 6*60
		if _, err := h.db.W.Exec(`INSERT INTO server_checks(server_id,ts,ok,latency_ms,error) VALUES(?,?,?,?,?)`, h.server, ts, ok, 10, ""); err != nil {
			t.Fatal(err)
		}
	}
	h.now = day.Add(12 * time.Hour)
	h.s.rollupAll(h.ctx, true)
	u, err := h.s.ServerUptime(h.ctx, h.server, 90)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Days) != 90 || u.Days[89].Day != "2026-06-01" || u.Days[89].UptimePct == nil || u.Days[88].UptimePct != nil {
		t.Fatalf("days: %+v", u.Days[88:])
	}
	want := 11.0 / 12.0 * 100
	got := *u.Windows["7d"].UptimePct
	if got < want-0.1 || got > want+0.1 {
		t.Fatalf("7d uptime %.3f, want %.3f", got, want)
	}
	if p := u.Windows["24h"].UptimePct; p == nil || *p < want-0.1 || *p > want+0.1 {
		t.Fatalf("24h uptime %v", p)
	}
	// A maintenance window over the failed hour excludes it after the
	// affected day is recomputed.
	ids := []int64{h.server}
	if _, err := h.s.CreateWindow(h.ctx, WindowInput{Title: "Upgrade", StartsAt: day.Add(5 * time.Hour).UnixMilli(), EndsAt: day.Add(6 * time.Hour).UnixMilli(), ServerIDs: &ids}, "admin"); err != nil {
		t.Fatal(err)
	}
	h.s.rollupAll(h.ctx, false)
	u, _ = h.s.ServerUptime(h.ctx, h.server, 90)
	if p := u.Windows["7d"].UptimePct; p == nil || *p != 100 || u.Days[89].MaintenanceMS != time.Hour.Milliseconds() {
		t.Fatalf("after maintenance: %v %+v", p, u.Days[89])
	}
	// The other server has no data at all.
	u, _ = h.s.ServerUptime(h.ctx, h.other, 7)
	if u.Windows["90d"].UptimePct != nil || len(u.Days) != 7 {
		t.Fatalf("no-data server: %+v", u.Windows["90d"])
	}
}

func TestStatusPageNeverLeaksInternals(t *testing.T) {
	h := newHarness(t)
	if _, err := h.s.PublicStatus(h.ctx); err != ErrStatusPageDisabled {
		t.Fatalf("disabled page: %v", err)
	}
	cfg := DefaultStatusPage()
	cfg.Enabled = true
	cfg.Title = "Family Media"
	cfg.PublishAutomatic = true
	cfg.Components = []Component{{ServerID: h.server, DisplayName: "Movies"}}
	if _, err := h.s.SaveStatusPageConfig(h.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.AccentColor = "red;background:url(x)"
	if _, err := h.s.SaveStatusPageConfig(h.ctx, bad); err == nil {
		t.Fatal("bad accent colour accepted")
	}

	// An automatic incident (public because the server is listed) with an
	// internal error message, a private manual incident, and a public
	// manual incident about the unlisted server.
	if _, err := h.srv.SetStatus(h.ctx, h.server, "offline", "dial tcp 192.168.1.5:8096: connection refused", 0, false); err != nil {
		t.Fatal(err)
	}
	h.status(h.server, "offline", "dial tcp 192.168.1.5:8096: connection refused")
	h.advance(3 * time.Minute)
	if _, err := h.s.CreateManual(h.ctx, CreateInput{Title: "user alice hammering nas-basement", Body: "secret notes", ServerIDs: []int64{h.server}}, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.CreateManual(h.ctx, CreateInput{Title: "seedbox", Body: "media.internal.example", Public: true, PublicTitle: "Seedbox down", ServerIDs: []int64{h.other}}, "admin"); err != nil {
		t.Fatal(err)
	}
	pub, err := h.s.CreateManual(h.ctx, CreateInput{Title: "internal title", Body: "Streams may be slow tonight.", Public: true, BodyPublic: true, PublicTitle: "Slow streaming", Severity: SevMinor}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.AddNote(h.ctx, pub.ID, NoteInput{Body: "root cause: 10.0.0.7 switch"}, "admin"); err != nil {
		t.Fatal(err)
	}
	h.s.invalidatePage()
	doc, err := h.s.PublicStatus(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	text := string(b)
	for _, leak := range []string{"nas-basement", "seedbox", "Seedbox", "192.168", "10.0.0.7", "8096", "internal.example", "connection refused",
		"alice", "secret notes", "internal title", "server_id", "\"id\"", "evidence", "last_error", "http"} {
		if strings.Contains(text, leak) {
			t.Errorf("public status leaks %q: %s", leak, text)
		}
	}
	if doc.Overall != PubOutage || len(doc.Components) != 1 || doc.Components[0].Name != "Movies" || doc.Components[0].Status != PubOutage {
		t.Fatalf("doc: %s", text)
	}
	if len(doc.Active) != 2 {
		t.Fatalf("active incidents: %s", text)
	}
	if !strings.Contains(text, "Streams may be slow tonight.") {
		t.Errorf("public opening message missing: %s", text)
	}
	for _, in := range doc.Active {
		for _, u := range in.Updates {
			if strings.Contains(u.Body, "root cause") {
				t.Fatal("private update published")
			}
		}
	}
}

func TestRetentionPolicies(t *testing.T) {
	for key, days := range map[string]int{"incidents": 365, "maintenance_windows": 365, "uptime_daily": 400} {
		p, ok := retention.Lookup(key)
		if !ok || p.DefaultDays != days || p.MinDays != uptimeDays || p.Fixed || p.Group != "Incidents" {
			t.Fatalf("%s policy = %+v, registered %v", key, p, ok)
		}
	}

	h := newHarness(t)
	start := h.now
	h.now = start.AddDate(-2, 0, 0)
	in, _ := h.s.CreateManual(h.ctx, CreateInput{Title: "old"}, "admin")
	_, _ = h.s.AddNote(h.ctx, in.ID, NoteInput{Resolve: true}, "admin")
	open, _ := h.s.CreateManual(h.ctx, CreateInput{Title: "still open"}, "admin")
	h.now = start.AddDate(0, 0, -100)
	recent, _ := h.s.CreateManual(h.ctx, CreateInput{Title: "recent"}, "admin")
	_, _ = h.s.AddNote(h.ctx, recent.ID, NoteInput{Resolve: true}, "admin")
	h.now = start

	day := 24 * time.Hour
	for _, end := range []time.Time{start.Add(-366 * day), start.Add(-364 * day), start.Add(day)} {
		if _, err := h.db.W.Exec(`INSERT INTO maintenance_windows(title,starts_at,ends_at,created_at,updated_at) VALUES('w',?,?,0,0)`,
			end.Add(-time.Hour).UnixMilli(), end.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []int{401, 400, 399, 1} {
		if _, err := h.db.W.Exec(`INSERT INTO uptime_daily(server_id,day,updated_at) VALUES(?,?,0)`,
			h.server, start.AddDate(0, 0, -d).Format(dayLayout)); err != nil {
			t.Fatal(err)
		}
	}

	m := retention.NewManager(h.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Now = func() time.Time { return start }
	m.BatchPause = 0
	ps, err := m.Policies(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	due := map[string]int64{}
	for _, p := range ps {
		if p.Due != nil {
			due[p.Key] = *p.Due
		}
	}
	if due["incidents"] != 1 || due["maintenance_windows"] != 1 || due["uptime_daily"] != 1 {
		t.Fatalf("due = %v", due)
	}
	rep, err := m.Run(h.ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Error != "" {
			t.Fatalf("%s: %s", r.Key, r.Error)
		}
	}
	if _, err := h.s.Store.Get(h.ctx, in.ID, 0); err != ErrNotFound {
		t.Fatal("old resolved incident kept")
	}
	var updates int
	_ = h.db.R.QueryRow(`SELECT COUNT(*) FROM incident_updates WHERE incident_id=?`, in.ID).Scan(&updates)
	if updates != 0 {
		t.Fatalf("timeline of a pruned incident kept: %d updates", updates)
	}
	for _, id := range []int64{open.ID, recent.ID} {
		if _, err := h.s.Store.Get(h.ctx, id, 0); err != nil {
			t.Fatalf("incident %d pruned: %v", id, err)
		}
	}
	var windows, days int
	_ = h.db.R.QueryRow(`SELECT COUNT(*) FROM maintenance_windows`).Scan(&windows)
	_ = h.db.R.QueryRow(`SELECT COUNT(*) FROM uptime_daily`).Scan(&days)
	if windows != 2 || days != 3 {
		t.Fatalf("kept windows=%d uptime days=%d", windows, days)
	}

	// The status page and uptime views need 90 days.
	if _, err := m.Update(h.ctx, map[string]*int{"uptime_daily": ptr(30)}, true); err == nil {
		t.Fatal("uptime history accepted a period shorter than 90 days")
	}
}

func ptr(n int) *int { return &n }
