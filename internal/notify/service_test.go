package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

type harness struct {
	t      *testing.T
	ctx    context.Context
	s      *Service
	hub    *events.Hub
	server int64
	other  int64
	now    time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	hub := events.NewHub()
	st := servers.NewStore(db, box)
	add := func(name string) int64 {
		id, err := st.Create(ctx, servers.Input{Name: name, Provider: providers.KindJellyfin, URL: "http://192.168.1.5:8096", APIKey: "k"}, nil, providers.Capabilities{})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	h := &harness{t: t, ctx: ctx, hub: hub, server: add("Home"), other: add("Other"), now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	h.s = NewService(db, box, hub, st, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{TLSCheckDelay: -1, BackoffBase: time.Second, BackoffMax: 8 * time.Second, MaxAttempts: 3})
	h.s.now = func() time.Time { return h.now }
	return h
}

func (h *harness) channel(name string, kind Kind, cfg string, sec map[string]string, quiet *QuietHours) int64 {
	h.t.Helper()
	id, err := h.s.Store.CreateChannel(h.ctx, ChannelInput{Name: name, Kind: kind, Config: []byte(cfg), Secret: sec, QuietHours: quiet})
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) webhook(name string) int64 {
	return h.channel(name, KindWebhook, `{}`, map[string]string{"url": "http://127.0.0.1:9/hook"}, nil)
}

func (h *harness) rule(in RuleInput) int64 {
	h.t.Helper()
	if in.Name == "" {
		in.Name = string(in.Trigger)
	}
	id, err := h.s.Store.CreateRule(h.ctx, in)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.s.Reload(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// drain empties the queue and returns the jobs.
func (h *harness) drain() []*job {
	var out []*job
	for {
		select {
		case j := <-h.s.queue:
			out = append(out, j)
			h.s.inflight.Add(-1)
		default:
			return out
		}
	}
}

func (h *harness) deliveries(status string) []*Delivery {
	h.t.Helper()
	list, err := h.s.Store.ListDeliveries(h.ctx, DeliveryFilter{Status: status, Limit: 500})
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

func (h *harness) play(topic string, playID int64, user string) {
	h.s.handleHub(h.ctx, events.Event{Topic: topic, ServerID: h.server, At: h.now, Data: sessions.PlaySummary{
		PlayID: playID, ServerID: h.server, ServerName: "Home", UserName: user, Title: "A Film", ItemType: "movie",
		Client: "Web", DeviceName: "TV", Method: "direct_play", WatchedMS: 3_600_000, Outcome: "completed"}})
}

func (h *harness) status(server int64, status string) {
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicServerStatus, ServerID: server, At: h.now, Data: map[string]any{"status": status, "message": "connection refused"}})
}

func intp(v int) *int { return &v }

func TestCooldownAndDeduplication(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, CooldownSeconds: intp(600)})

	h.play(events.TopicPlayStarted, 1, "alice")
	h.play(events.TopicPlayStarted, 1, "alice") // same occurrence again
	if n := len(h.drain()); n != 1 {
		t.Fatalf("first play: %d jobs", n)
	}
	h.now = h.now.Add(time.Minute)
	h.play(events.TopicPlayStarted, 2, "ALICE") // same user (case-insensitive) within the cooldown
	h.play(events.TopicPlayStarted, 3, "bob")   // different dedup key
	if jobs := h.drain(); len(jobs) != 1 || jobs[0].ev.Fields["User"] != "bob" {
		t.Fatalf("within cooldown: %+v", jobs)
	}
	h.now = h.now.Add(10 * time.Minute)
	h.play(events.TopicPlayStarted, 4, "alice")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("after cooldown: %d jobs", n)
	}
	reasons := map[string]int{}
	for _, d := range h.deliveries(StatusSuppressed) {
		reasons[d.Reason]++
		if d.DedupKey == "" || d.Title == "" {
			t.Fatalf("log row lacks key or title: %+v", d)
		}
	}
	if reasons["duplicate"] != 1 || reasons["cooldown"] != 1 {
		t.Fatalf("suppressed: %v", reasons)
	}
}

func TestStoppedCompletedFiltersAndRouting(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigPlayCompleted, ChannelIDs: []int64{ch}})
	h.rule(RuleInput{Trigger: TrigPlayStopped, ChannelIDs: []int64{ch}, Conditions: Conditions{Outcomes: []string{"abandoned"}}})
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, ServerIDs: []int64{h.other}})
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, Conditions: Conditions{ExcludeUsers: []string{"Alice"}}})

	h.play(events.TopicPlayStopped, 1, "alice") // completed: only play_completed matches
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigPlayCompleted || jobs[0].ev.Fields["Watched"] != "1h 00m" {
		t.Fatalf("stopped: %+v", jobs)
	}
	h.play(events.TopicPlayStarted, 2, "alice") // excluded user; other rule routed to another server
	if n := len(h.drain()); n != 0 {
		t.Fatalf("filtered start produced %d jobs", n)
	}
	h.play(events.TopicPlayStarted, 3, "bob")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("bob: %d jobs", n)
	}
}

func TestQuietHoursSuppressUnlessBypassed(t *testing.T) {
	h := newHarness(t)
	quiet := h.channel("phone", KindWebhook, `{}`, map[string]string{"url": "http://127.0.0.1:9/x"},
		&QuietHours{Enabled: true, Start: "22:00", End: "07:00", Timezone: "UTC"})
	h.rule(RuleInput{Name: "normal", Trigger: TrigServerOffline, ChannelIDs: []int64{quiet}, CooldownSeconds: intp(3600)})
	h.rule(RuleInput{Name: "critical", Trigger: TrigServerOffline, ChannelIDs: []int64{quiet}, CooldownSeconds: intp(0), BypassQuietHours: true})

	h.now = time.Date(2026, 6, 1, 23, 0, 0, 0, time.UTC)
	h.status(h.server, "offline")
	jobs := h.drain()
	if len(jobs) != 1 {
		t.Fatalf("at night: %d jobs", len(jobs))
	}
	sup := h.deliveries(StatusSuppressed)
	if len(sup) != 1 || sup[0].Reason != "quiet_hours" || sup[0].ChannelID == nil {
		t.Fatalf("suppressed: %+v", sup)
	}
	// A suppressed notification does not start the cooldown.
	h.status(h.server, "online")
	h.now = time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)
	h.drain()
	h.status(h.server, "offline")
	if n := len(h.drain()); n != 2 {
		t.Fatalf("morning: %d jobs", n)
	}
}

func TestServerRestoredAndEscalation(t *testing.T) {
	h := newHarness(t)
	primary, oncall := h.webhook("primary"), h.webhook("on-call")
	restored := h.webhook("restored")
	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{primary}, CooldownSeconds: intp(0),
		Escalation: &Escalation{AfterMinutes: 10, ChannelIDs: []int64{oncall}}})
	h.rule(RuleInput{Trigger: TrigServerRestored, ChannelIDs: []int64{restored}, CooldownSeconds: intp(0)})

	h.status(h.server, "degraded") // one failed poll is not offline
	h.status(h.server, "online")   // and recovering from it is not "restored"
	if n := len(h.drain()); n != 0 {
		t.Fatalf("degraded: %d jobs", n)
	}
	start := h.now
	h.status(h.server, "offline")
	if jobs := h.drain(); len(jobs) != 1 || jobs[0].channelID != primary {
		t.Fatalf("offline: %+v", jobs)
	}
	h.now = start.Add(5 * time.Minute)
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("escalated too early")
	}
	h.now = start.Add(11 * time.Minute)
	h.s.checkEscalations(h.ctx)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].channelID != oncall || !jobs[0].ev.Escalation || jobs[0].ev.Fields["OfflineFor"] != "11m" {
		t.Fatalf("escalation: %+v", jobs)
	}
	r := render(Template{}, jobs[0].ev, nil, false)
	if !strings.HasPrefix(r.Title, "Still offline: Home") || r.Severity != SevCritical {
		t.Fatalf("escalation message %q %s", r.Title, r.Severity)
	}
	h.now = start.Add(30 * time.Minute)
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("escalated twice")
	}
	h.status(h.server, "online")
	jobs = h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigServerRestored || jobs[0].ev.Fields["DownFor"] != "30m" {
		t.Fatalf("restored: %+v", jobs)
	}
	// Restored before the escalation is due: no escalation.
	start = h.now
	h.status(h.server, "offline")
	h.now = start.Add(2 * time.Minute)
	h.status(h.server, "online")
	h.drain()
	h.now = start.Add(20 * time.Minute)
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("escalated after recovery")
	}
	esc := 0
	for _, d := range h.deliveries("") {
		if d.Escalation {
			esc++
		}
	}
	if esc != 1 {
		t.Fatalf("escalation rows: %d", esc)
	}
}

func snapshot(server int64, n int, mbps float64) *sessions.ServerSnapshot {
	snap := &sessions.ServerSnapshot{ServerID: server, ServerName: "Home", Provider: "jellyfin", Status: "online"}
	for i := 0; i < n; i++ {
		ls := sessions.LiveSession{}
		ls.UserName, ls.Item.Title, ls.Method, ls.State = "u", "t", providers.MethodTranscode, providers.StatePlaying
		ls.Source.Bitrate = 40_000_000
		ls.Output = &providers.StreamInfo{Bitrate: int64(mbps * 1e6)}
		snap.Sessions = append(snap.Sessions, ls)
	}
	return snap
}

func TestThresholdTriggersFireOnCrossing(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigTranscodes, ChannelIDs: []int64{ch}, Conditions: Conditions{MinTranscodes: 2}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigBandwidth, ChannelIDs: []int64{ch}, Conditions: Conditions{MinMbps: 25}, CooldownSeconds: intp(0)})
	var fired []Trigger
	for _, n := range []int{1, 2, 3, 1, 2} {
		h.now = h.now.Add(time.Minute)
		h.s.handleHub(h.ctx, events.Event{Topic: events.TopicSessions, ServerID: h.server, At: h.now, Data: snapshot(h.server, n, 10)})
		for _, j := range h.drain() {
			fired = append(fired, j.ev.Trigger)
		}
	}
	// Transcodes cross 2 at steps 2 and 5; bandwidth (10 Mbps each) crosses 25 at step 3 only.
	want := []Trigger{TrigTranscodes, TrigBandwidth, TrigTranscodes}
	if len(fired) != len(want) {
		t.Fatalf("fired %v", fired)
	}
	for i := range want {
		if fired[i] != want[i] {
			t.Fatalf("fired %v", fired)
		}
	}
}

func TestNewUserDeviceAndTLSEvents(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigNewUser, ChannelIDs: []int64{ch}})
	h.rule(RuleInput{Trigger: TrigNewDevice, ChannelIDs: []int64{ch}, Conditions: Conditions{Clients: []string{"web"}}})
	h.rule(RuleInput{Trigger: TrigTLSExpiring, ChannelIDs: []int64{ch}, Conditions: Conditions{DaysBefore: 7}})

	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicUserNew, ServerID: h.server, At: h.now, Data: sessions.NewUser{ServerID: h.server, UserID: "u9", UserName: "zoe", Source: "inventory"}})
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicDeviceNew, ServerID: h.server, At: h.now, Data: sessions.NewDevice{ServerID: h.server, DeviceID: "d1", DeviceName: "Phone", Client: "Android"}})
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicDeviceNew, ServerID: h.server, At: h.now, Data: sessions.NewDevice{ServerID: h.server, DeviceID: "d2", DeviceName: "Browser", Client: "Web"}})
	tls := func(days int) {
		h.s.handleHub(h.ctx, events.Event{Topic: events.TopicServerTLS, ServerID: h.server, At: h.now,
			Data: TLSStatus{ServerID: h.server, Host: "media.example.com:443", NotAfter: h.now.Add(time.Duration(days)*24*time.Hour + time.Hour), Subject: "media.example.com", Issuer: "CA"}})
	}
	tls(30) // outside days_before
	tls(5)
	jobs := h.drain()
	if len(jobs) != 3 || jobs[0].ev.Fields["User"] != "zoe" || jobs[0].ev.ServerName != "Home" || jobs[1].ev.Fields["Device"] != "Browser" ||
		jobs[2].ev.Fields["DaysLeft"] != int64(5) || jobs[2].ev.Fields["Expired"] != false {
		t.Fatalf("jobs: %d %+v", len(jobs), jobs)
	}
	r := render(Template{}, jobs[2].ev, nil, false)
	if !strings.Contains(r.Title, "expires in 5 days") {
		t.Fatalf("tls title %q", r.Title)
	}
}

func TestRetriesBackoffAndRetryAfter(t *testing.T) {
	h := newHarness(t)
	rec := newRecorder(t, http.StatusTooManyRequests, "slow down", map[string]string{"Retry-After": "5"})
	h.s.hc = rec.srv.Client()
	ch := h.channel("hook", KindWebhook, `{}`, map[string]string{"url": rec.srv.URL + "/hook?token=SECRETTOKEN"}, nil)
	h.rule(RuleInput{Trigger: TrigNewUser, ChannelIDs: []int64{ch}})
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicUserNew, ServerID: h.server, At: h.now, Data: sessions.NewUser{UserID: "x", UserName: "x"}})
	j := h.drain()[0]
	h.s.inflight.Add(1) // drain released it; the job is still in flight

	h.s.run(h.ctx, j)
	select {
	case rj := <-h.s.retryc:
		if d := rj.due.Sub(h.now); d < 5*time.Second {
			t.Fatalf("Retry-After not honoured: %s", d)
		}
	default:
		t.Fatal("no retry scheduled")
	}
	if d := h.deliveries(StatusRetrying); len(d) != 1 || d[0].Attempts != 1 || strings.Contains(d[0].LastError, "SECRET") {
		t.Fatalf("retrying row: %+v", d)
	}
	// Server errors back off exponentially within the cap.
	rec.status, rec.hdr = 500, nil
	h.s.run(h.ctx, j)
	rj := <-h.s.retryc
	if d := rj.due.Sub(h.now); d < time.Second || d > 2*time.Second {
		t.Fatalf("second backoff %s", d)
	}
	// The last attempt fails for good.
	h.s.run(h.ctx, j)
	if d := h.deliveries(StatusFailed); len(d) != 1 || d[0].Attempts != 3 {
		t.Fatalf("failed row: %+v", d)
	}
	if h.s.inflight.Load() != 0 {
		t.Fatalf("inflight %d", h.s.inflight.Load())
	}
	// A Retry-After beyond the limit fails immediately.
	rec.status, rec.hdr = 429, map[string]string{"Retry-After": "86400"}
	h.s.inflight.Add(1)
	j2 := &job{deliveryID: j.deliveryID, channelID: ch, ev: j.ev}
	h.s.run(h.ctx, j2)
	if d := h.deliveries(StatusFailed); len(d) != 1 || d[0].Reason != "rate_limited" {
		t.Fatalf("long retry-after: %+v", d)
	}
	if b := h.s.backoff(10, 0); b > 8*time.Second {
		t.Fatalf("backoff cap exceeded: %s", b)
	}
}

func TestQueueBoundDropsWhenFull(t *testing.T) {
	h := newHarness(t)
	h.s.opts.QueueSize = 2
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	for i := int64(1); i <= 4; i++ {
		h.play(events.TopicPlayStarted, i, "u")
	}
	if len(h.s.queue) != 2 || len(h.deliveries(StatusDropped)) != 2 {
		t.Fatalf("queue %d dropped %d", len(h.s.queue), len(h.deliveries(StatusDropped)))
	}
}

func TestSendTestRedactsSecretsAndInApp(t *testing.T) {
	h := newHarness(t)
	echo := newRecorder(t, 400, "", nil)
	echo.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "bad request: "+r.URL.String())
	})
	h.s.hc = echo.srv.Client()
	ch := h.channel("hook", KindWebhook, `{}`, map[string]string{"url": echo.srv.URL + "/hooks/SECRETTOKEN?k=SECRETKEY"}, nil)
	res, err := h.s.SendTest(h.ctx, ch, TestInput{})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Error == "" || strings.Contains(res.Error, "SECRET") {
		t.Fatalf("test result %+v", res)
	}
	for _, d := range h.deliveries("") {
		if strings.Contains(d.LastError, "SECRET") || !d.Test {
			t.Fatalf("log row %+v", d)
		}
	}

	// In-app delivery stores a notification and publishes it.
	sub := h.hub.Subscribe(4, func(e events.Event) bool { return e.Topic == events.TopicNotification })
	defer sub.Close()
	inapp := h.channel("ui", KindInApp, `{}`, nil, nil)
	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{inapp}})
	h.status(h.server, "offline")
	h.status(h.other, "offline")
	for _, j := range h.drain() {
		h.s.inflight.Add(1)
		h.s.run(h.ctx, j)
	}
	select {
	case e := <-sub.C:
		if n, ok := e.Data.(*InApp); !ok || n.Title == "" || e.ServerID == 0 {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification event")
	}
	if _, err := h.s.Store.db.W.Exec(`INSERT INTO accounts(id,username,password_hash,role_id,created_at,updated_at) VALUES(1,'a','x',1,0,0)`); err != nil {
		t.Fatal(err)
	}
	all, unread, err := h.s.Store.ListInbox(h.ctx, InboxFilter{AccountID: 1})
	if err != nil || len(all) != 2 || unread != 2 {
		t.Fatalf("inbox %d unread %d %v", len(all), unread, err)
	}
	scoped, unread, _ := h.s.Store.ListInbox(h.ctx, InboxFilter{AccountID: 1, Scope: []int64{h.other}})
	if len(scoped) != 1 || *scoped[0].ServerID != h.other || unread != 1 {
		t.Fatalf("scoped inbox %+v", scoped)
	}
	// Marking everything read with a scope only touches visible rows.
	if n, err := h.s.Store.MarkRead(h.ctx, 1, []int64{h.other}, nil, true); err != nil || n != 1 {
		t.Fatalf("mark read %d %v", n, err)
	}
	if _, unread, _ = h.s.Store.ListInbox(h.ctx, InboxFilter{AccountID: 1}); unread != 1 {
		t.Fatalf("unread after scoped mark: %d", unread)
	}
}
