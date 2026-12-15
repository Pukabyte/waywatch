package diagnostics

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/retention"
)

func TestRetentionPolicies(t *testing.T) {
	for key, days := range map[string]int{"diag_play_samples": 180, "diag_endpoint_results": 90} {
		p, ok := retention.Lookup(key)
		if !ok || p.DefaultDays != days || p.Fixed || p.MaxDays != 0 || p.Group != "Diagnostics" {
			t.Fatalf("%s policy = %+v, registered %v", key, p, ok)
		}
	}

	e := newEnv(t)
	day := 24 * time.Hour
	oldPlay := e.play(t, e.now.Add(-200*day), "transcode", "[]", 0)
	newPlay := e.play(t, e.now.Add(-170*day), "transcode", "[]", 0)
	for _, p := range []struct {
		id   int64
		last time.Time
	}{{oldPlay, e.now.Add(-181 * day)}, {newPlay, e.now.Add(-179 * day)}} {
		if _, err := e.db.W.Exec(`INSERT INTO diag_play_samples(play_id,server_id,first_ts,last_ts,samples) VALUES(?,?,?,?,1)`,
			p.id, e.server, p.last.UnixMilli(), p.last.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	res, err := e.db.W.Exec(`INSERT INTO diag_endpoints(server_id,label,url,max_bytes,max_seconds,parallel,max_mbps,created_at,updated_at)
		VALUES(?,'CDN','https://cdn.example.com',1,1,1,1,0,0)`, e.server)
	if err != nil {
		t.Fatal(err)
	}
	ep, _ := res.LastInsertId()
	for _, ts := range []time.Time{e.now.Add(-91 * day), e.now.Add(-92 * day), e.now.Add(-89 * day)} {
		if _, err := e.db.W.Exec(`INSERT INTO diag_endpoint_results(endpoint_id,ts,ok,result) VALUES(?,?,1,'{}')`, ep, ts.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}

	m := retention.NewManager(e.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Now = func() time.Time { return e.now }
	m.BatchPause = 0
	rep, err := m.Run(e.ctx, "manual")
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
	if affected["diag_play_samples"] != 1 || affected["diag_endpoint_results"] != 2 {
		t.Fatalf("affected = %v", affected)
	}
	var samples, results, plays int
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM diag_play_samples WHERE play_id=?`, newPlay).Scan(&samples)
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM diag_endpoint_results`).Scan(&results)
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM plays`).Scan(&plays)
	if samples != 1 || results != 1 || plays != 2 {
		t.Fatalf("kept samples=%d results=%d plays=%d", samples, results, plays)
	}
}
