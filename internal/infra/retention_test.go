package infra

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/retention"
)

func TestRetentionPolicies(t *testing.T) {
	want := map[string]struct {
		def, min, max int
		owner         bool
	}{
		"infra_metrics_raw":    {1, 1, 0, true},
		"infra_metrics_5m":     {8, 1, 0, true},
		"infra_metrics_hourly": {90, 8, 90, false},
		"infra_probe_results":  {7, 1, 0, false},
		"infra_enrollments":    {7, 1, 0, false},
	}
	for key, w := range want {
		p, ok := retention.Lookup(key)
		if !ok || p.DefaultDays != w.def || p.MinDays != w.min || p.MaxDays != w.max || p.OwnerPrunes != w.owner || p.Fixed != w.owner {
			t.Fatalf("%s policy = %+v, registered %v", key, p, ok)
		}
	}

	s, db := newSvc(t)
	ctx := context.Background()
	a := enroll(t, s, agentproto.RoleMetrics, agentproto.RoleProbe)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	for _, r := range []struct {
		res int
		ts  int64
	}{
		{0, ago(2 * day)}, {300, ago(9 * day)}, // owner-pruned tiers: the job leaves them
		{3600, ago(91 * day)}, {3600, ago(92 * day)}, {3600, ago(89 * day)},
	} {
		if _, err := db.W.Exec(`INSERT INTO infra_metrics(agent_id,res,metric,label,ts,avg,min,max,n) VALUES(?,?,?,'',?,1,1,1,1)`,
			a.ID, r.res, agentproto.CPUPercent, r.ts); err != nil {
			t.Fatal(err)
		}
	}
	res, err := db.W.Exec(`INSERT INTO infra_probe_checks(name,kind,target,interval_seconds,timeout_ms,created_at,updated_at) VALUES('c','tcp','example.com:443',60,5000,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	check, _ := res.LastInsertId()
	for _, ts := range []int64{ago(8 * day), ago(6 * day)} {
		if _, err := db.W.Exec(`INSERT INTO infra_probe_results(check_id,agent_id,ts,ok) VALUES(?,?,?,1)`, check, a.ID, ts); err != nil {
			t.Fatal(err)
		}
	}
	// The enrollment used by enroll() expires in the test's real time; add
	// one that expired long ago.
	if _, err := db.W.Exec(`INSERT INTO infra_enrollments(token_hash,prefix,created_at,expires_at) VALUES('h','wwe_x',?,?)`, ago(10*day), ago(8*day)); err != nil {
		t.Fatal(err)
	}

	m := retention.NewManager(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Now = func() time.Time { return now }
	m.BatchSize = 1 // exercise the batched primary-key delete
	m.BatchPause = 0
	rep, err := m.Run(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	affected := map[string]int64{}
	for _, r := range rep.Results {
		if r.Error != "" {
			t.Fatalf("%s: %s", r.Key, r.Error)
		}
		affected[r.Key] = r.Affected
	}
	if _, ran := affected["infra_metrics_raw"]; ran {
		t.Fatal("the retention job pruned an owner-pruned tier")
	}
	if affected["infra_metrics_hourly"] != 2 || affected["infra_probe_results"] != 1 || affected["infra_enrollments"] != 1 {
		t.Fatalf("affected = %v", affected)
	}
	var raw, five, hourly int
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=0`).Scan(&raw)
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=300`).Scan(&five)
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=3600`).Scan(&hourly)
	if raw != 1 || five != 1 || hourly != 1 {
		t.Fatalf("kept raw=%d five=%d hourly=%d", raw, five, hourly)
	}

	// The service's own hourly pass prunes only the raw and 5-minute tiers.
	s.now = func() time.Time { return now }
	if _, err := db.W.Exec(`INSERT INTO infra_metrics(agent_id,res,metric,label,ts,avg,min,max,n) VALUES(?,3600,?,'',?,1,1,1,1)`,
		a.ID, agentproto.CPUPercent, ago(100*day)); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=0`).Scan(&raw)
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=300`).Scan(&five)
	db.R.QueryRow(`SELECT COUNT(*) FROM infra_metrics WHERE res=3600`).Scan(&hourly)
	if raw != 0 || five != 0 || hourly != 2 {
		t.Fatalf("after service prune raw=%d five=%d hourly=%d", raw, five, hourly)
	}
}
