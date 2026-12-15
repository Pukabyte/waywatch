package diagnostics

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

type env struct {
	ctx    context.Context
	db     *database.DB
	s      *Service
	server int64
	now    time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := servers.NewStore(db, box)
	id, err := st.Create(ctx, servers.Input{Name: "Home", Provider: providers.KindJellyfin, URL: "http://192.168.1.5:8096", APIKey: "k"}, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{ctx: ctx, db: db, server: id, now: time.Date(2026, 6, 1, 20, 0, 0, 0, time.UTC)}
	e.s = NewService(db, events.NewHub(), st, slog.New(slog.NewTextHandler(io.Discard, nil)), "test", Options{})
	e.s.now = func() time.Time { return e.now }
	return e
}

func (e *env) play(t *testing.T, start time.Time, method, reasons string, stalls int) int64 {
	t.Helper()
	res, err := e.db.W.Exec(`INSERT INTO plays(server_id,user_name,title,client,device_name,started_at,stopped_at,last_seen_at,play_method,video_decision,transcode_reasons,state,outcome,end_reason,ip_address)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,'ended','completed','stopped','203.0.113.9')`, e.server, "alice", "A Film", "Web", "TV",
		start.UnixMilli(), start.Add(time.Hour).UnixMilli(), start.Add(time.Hour).UnixMilli(), method, "transcode", reasons)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for i := 0; i < stalls; i++ {
		if _, err := e.db.W.Exec(`INSERT INTO play_events(play_id,ts,kind,position_ms,details) VALUES(?,?,?,?,'{}')`, id, start.Add(time.Duration(i+1)*time.Minute).UnixMilli(), "stall_suspected", 1000); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestCollectorAndPlayDiagnosis(t *testing.T) {
	e := newEnv(t)
	start := e.now.Add(-2 * time.Hour)
	id := e.play(t, start, "transcode", `["VideoCodecNotSupported"]`, 1)
	// A failed poll during the play.
	if _, err := e.db.W.Exec(`INSERT INTO server_checks(server_id,ts,ok,latency_ms,error) VALUES(?,?,0,NULL,'timeout'),(?,?,1,12,'')`,
		e.server, start.Add(10*time.Minute).UnixMilli(), e.server, start.Add(11*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	speed := func(v float64) *float64 { return &v }
	for i, sp := range []float64{0.5, 0.6, 1.4, 0.7} {
		snap := &sessions.ServerSnapshot{ServerID: e.server, Sessions: []sessions.LiveSession{{PlayID: id, ServerID: e.server,
			Session: providers.Session{State: providers.StatePlaying, Method: providers.MethodTranscode, PositionMS: int64(i) * 10_000,
				Item:      providers.MediaItem{DurationMS: 6_000_000},
				Transcode: &providers.TranscodeInfo{Speed: speed(sp), Progress: speed(1), HWAccel: "vaapi"}}}}}
		e.s.observe(e.ctx, snap, start.Add(time.Duration(i+1)*time.Minute))
	}
	// Paused samples do not count towards speed.
	paused := &sessions.ServerSnapshot{ServerID: e.server, Sessions: []sessions.LiveSession{{PlayID: id,
		Session: providers.Session{State: providers.StatePaused, Method: providers.MethodTranscode, Transcode: &providers.TranscodeInfo{Speed: speed(0.01)}}}}}
	e.s.observe(e.ctx, paused, start.Add(5*time.Minute))
	e.s.flush(e.ctx, true)

	sm, _, err := e.s.loadSamples(e.ctx, id)
	if err != nil || sm == nil {
		t.Fatalf("samples: %v %v", sm, err)
	}
	if sm.Samples != 5 || sm.SpeedSamples != 4 || sm.SlowSamples != 3 || *sm.MinSpeed != 0.5 || sm.HWAccel != "vaapi" || sm.MinLeadMS == nil {
		t.Fatalf("aggregate: %+v", sm)
	}

	d, err := e.s.DiagnosePlay(e.ctx, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"transcode_slow", "stall_suspected", "server_unreachable", "client_unsupported_format"} {
		if find(d.Findings, code) == nil {
			t.Errorf("missing %s", code)
		}
	}
	if d.Checks.Total != 2 || d.Checks.Failed != 1 || d.Checks.ObservedFrom != ObservedFrom {
		t.Fatalf("checks: %+v", d.Checks)
	}
	var sources = map[string]bool{}
	for i, it := range d.Timeline {
		sources[it.Source] = true
		if i > 0 && it.TS < d.Timeline[i-1].TS {
			t.Fatal("timeline not sorted")
		}
	}
	if !sources["play"] || !sources["server_check"] || !sources["transcoder"] {
		t.Fatalf("timeline sources: %v", sources)
	}
	// Scope is enforced.
	if _, err := e.s.DiagnosePlay(e.ctx, id, []int64{e.server + 1}); err != ErrNotFound {
		t.Fatalf("out of scope: %v", err)
	}
}

func TestOverview(t *testing.T) {
	e := newEnv(t)
	base := e.now.Add(-24 * time.Hour)
	for i := 0; i < 4; i++ {
		e.play(t, base.Add(time.Duration(i)*time.Hour), "transcode", `["ContainerBitrateExceedsLimit"]`, 2)
	}
	e.play(t, base, "direct_play", `[]`, 0)
	e.play(t, base.AddDate(0, 0, -30), "transcode", `["ContainerBitrateExceedsLimit"]`, 0) // outside the window
	ov, err := e.s.Overview(e.ctx, OverviewFilter{From: e.now.Add(-7 * 24 * time.Hour).UnixMilli(), To: e.now.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Summary.Plays != 5 || ov.Summary.Converted != 4 || ov.Summary.WithStalls != 4 {
		t.Fatalf("summary: %+v", ov.Summary)
	}
	if len(ov.Flagged) != 4 {
		t.Fatalf("flagged: %+v", ov.Flagged)
	}
	if find(ov.Findings, "bitrate_limited_plays") == nil || find(ov.Findings, "repeated_stalls_device") == nil {
		t.Fatalf("findings: %+v", ov.Findings)
	}
	if len(ov.Availability) != 1 {
		t.Fatalf("availability: %+v", ov.Availability)
	}
}

func TestEndpointStoreAndRunLimits(t *testing.T) {
	e := newEnv(t)
	srv, _ := fileServer(t, 1<<20, true)
	ep, err := e.s.CreateEndpoint(e.ctx, EndpointInput{ServerID: e.server, Label: "Origin", Kind: "origin", URL: srv.URL, TestPath: "/test.bin"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if ep.Limits != DefaultLimits || ep.AllowPrivate {
		t.Fatalf("endpoint: %+v", ep)
	}
	e.now = time.Now()
	e.s.now = time.Now
	res, err := e.s.RunEndpoint(e.ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Connect == nil || !res.Connect.Blocked {
		t.Fatalf("saved without servers.manage, loopback must stay blocked: %+v", res)
	}
	if _, err := e.s.RunEndpoint(e.ctx, ep.ID); err != ErrTooSoon {
		t.Fatalf("second run: %v", err)
	}
	list, err := e.s.Endpoints(e.ctx, e.server, nil)
	if err != nil || len(list) != 1 || list[0].LastResult == nil || list[0].LastResult.OK {
		t.Fatalf("list: %+v %v", list, err)
	}
	if l, _ := e.s.Endpoints(e.ctx, 0, []int64{}); len(l) != 0 {
		t.Fatal("empty scope sees endpoints")
	}
	if err := e.s.DeleteEndpoint(e.ctx, ep.ID); err != nil {
		t.Fatal(err)
	}
}
