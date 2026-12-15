package infra

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
)

func newSvc(t *testing.T) (*Service, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, events.NewHub(), nil), db
}

func enroll(t *testing.T, s *Service, roles ...string) *AgentIdentity {
	t.Helper()
	ctx := context.Background()
	raw, _, err := s.CreateEnrollment(ctx, 0, EnrollmentInput{Name: "host", Roles: roles})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := s.Enroll(ctx, agentproto.EnrollRequest{Token: raw}, "203.0.113.1")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Authenticate(ctx, resp.Credential)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRollupAndRetention(t *testing.T) {
	s, db := newSvc(t)
	ctx := context.Background()
	a := enroll(t, s, agentproto.RoleMetrics)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base.Add(90 * time.Minute) }
	// 10 samples 30 s apart in the 10:00-10:05 bucket: values 0..9.
	var samples []agentproto.Sample
	for i := range 10 {
		samples = append(samples, agentproto.Sample{TS: base.Add(time.Duration(i) * 30 * time.Second).UnixMilli(),
			Values: []agentproto.Value{{Metric: agentproto.CPUPercent, Value: float64(i)}}})
	}
	if _, err := s.IngestReport(ctx, a, agentproto.Report{Samples: samples}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(ctx, false); err != nil { // idempotent
		t.Fatal(err)
	}
	var avg, mn, mx float64
	var n int
	if err := db.R.QueryRow(`SELECT avg,min,max,n FROM infra_metrics WHERE res=300 AND ts=?`, base.UnixMilli()).Scan(&avg, &mn, &mx, &n); err != nil {
		t.Fatal(err)
	}
	if avg != 4.5 || mn != 0 || mx != 9 || n != 10 {
		t.Fatalf("5m rollup avg=%v min=%v max=%v n=%d", avg, mn, mx, n)
	}
	if err := db.R.QueryRow(`SELECT avg,n FROM infra_metrics WHERE res=3600 AND ts=?`, base.UnixMilli()).Scan(&avg, &n); err != nil {
		t.Fatal(err)
	}
	if avg != 4.5 || n != 10 {
		t.Fatalf("hourly rollup avg=%v n=%d", avg, n)
	}

	// A query spanning two days uses the 5-minute rollups.
	res, err := s.QuerySeries(ctx, a.ID, []string{agentproto.CPUPercent}, base.Add(-24*time.Hour).UnixMilli(), base.Add(2*time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolution != 300 || len(res.Series) != 1 || res.Series[0].Points[0][1] != 4.5 {
		t.Fatalf("%+v", res)
	}

	// Two days later raw rows are gone, rollups remain.
	s.now = func() time.Time { return base.Add(48 * time.Hour) }
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var raw, five int
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=0`).Scan(&raw)
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=300`).Scan(&five)
	if raw != 0 || five != 1 {
		t.Fatalf("after prune raw=%d five=%d", raw, five)
	}
}

func TestChooseResolution(t *testing.T) {
	now := time.Now().UnixMilli()
	h := int64(3600_000)
	if r := chooseResolution(now-h, now, now); r != 0 {
		t.Fatalf("1h -> %d", r)
	}
	if r := chooseResolution(now-3*24*h, now, now); r != 300 {
		t.Fatalf("3d -> %d", r)
	}
	if r := chooseResolution(now-30*24*h, now, now); r != 3600 {
		t.Fatalf("30d -> %d", r)
	}
	// A short range older than raw retention falls back to rollups.
	if r := chooseResolution(now-48*h, now-47*h, now); r != 300 {
		t.Fatalf("old 1h -> %d", r)
	}
}

func TestAggregate(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, CheckUnknown},
		{[]string{CheckUnknown}, CheckUnknown},
		{[]string{CheckOK, CheckUnknown}, CheckOK},
		{[]string{CheckOK, CheckDown}, CheckPartial},
		{[]string{CheckDown, CheckDown}, CheckDown},
		{[]string{CheckPartial, CheckOK}, CheckPartial},
	}
	for _, c := range cases {
		if got := aggregate(slices.Values(c.in)); got != c.want {
			t.Errorf("%v -> %s, want %s", c.in, got, c.want)
		}
	}
}

func TestStaleResultsBecomeUnknown(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	a := enroll(t, s, agentproto.RoleProbe)
	c, err := s.CreateCheck(ctx, ProbeCheckInput{Name: "tcp", Kind: agentproto.ProbeTCP, Target: "media.example.com:443", IntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IngestResults(ctx, a, []agentproto.ProbeResult{{CheckID: c.ID, TS: s.nowMS(), OK: true}}, ""); err != nil {
		t.Fatal(err)
	}
	st, _ := s.CheckStatuses(ctx, []ProbeCheck{c})
	if st[c.ID].Status != CheckOK {
		t.Fatalf("%+v", st[c.ID])
	}
	real := s.now
	s.now = func() time.Time { return real().Add(10 * time.Minute) }
	st, _ = s.CheckStatuses(ctx, []ProbeCheck{c})
	if st[c.ID].Status != CheckUnknown {
		t.Fatalf("stale result still counted: %+v", st[c.ID])
	}
}

func TestAgentGoesOffline(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	a := enroll(t, s, agentproto.RoleMetrics)
	if err := s.Touch(ctx, a, ""); err != nil {
		t.Fatal(err)
	}
	sub := s.hub.Subscribe(8, func(e events.Event) bool { return e.Topic == events.TopicAgentStatus })
	defer sub.Close()
	s.refreshStatuses(ctx) // baseline
	real := s.now
	s.now = func() time.Time { return real().Add(5 * time.Minute) }
	s.refreshStatuses(ctx)
	select {
	case e := <-sub.C:
		ev := e.Data.(AgentStatusEvent)
		if ev.AgentID != a.ID || ev.Status != StatusOffline || ev.Previous != StatusOnline {
			t.Fatalf("%+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no offline event")
	}
}
