package metrics

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/promtext"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// allowedLabels is the complete set of label names Waywatch may export.
// Adding one needs a cardinality review and an update of docs/prometheus.md.
var allowedLabels = []string{
	"version", "goversion", "collector",
	"server_id", "server_name", "provider", "state", "method", "library_kind",
	"status", "channel_kind", "operation", "source", "outcome", "le",
	"integration_id", "integration_name", "kind",
}

func setup(t *testing.T) (*Collector, *database.DB, *integrations.Store) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	srv := servers.NewStore(db, box)
	is := integrations.NewStore(db, box)
	c := New(Options{DB: db, Servers: srv, Integrations: is, Version: "test", StartedAt: time.Now(), DBPath: path})
	return c, db, is
}

func TestSettingsDefaultDisabled(t *testing.T) {
	c, _, _ := setup(t)
	ctx := context.Background()
	st, err := c.Settings(ctx)
	if err != nil || st.Enabled || st.AllowUnauthenticated {
		t.Fatalf("default settings %+v %v", st, err)
	}
	if err := c.SaveSettings(ctx, Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c.settings.Store(nil) // force a reload from the database
	if st, _ := c.Settings(ctx); !st.Enabled {
		t.Fatal("settings not persisted")
	}
}

func TestExpositionIsValidAndLowCardinality(t *testing.T) {
	c, db, is := setup(t)
	ctx := context.Background()
	now := database.NowMS()
	mustExec(t, db, `INSERT INTO servers(id,name,provider,url,credential_enc,status,version,created_at,updated_at) VALUES(1,'Main "box"','jellyfin','http://h',x'00','online','10.11.0',?,?)`, now, now)
	mustExec(t, db, `INSERT INTO server_checks(server_id,ts,ok,latency_ms) VALUES(1,?,1,42),(1,?,0,NULL),(1,?,1,35)`, now-3000, now-2000, now-1000)
	mustExec(t, db, `INSERT INTO plays(server_id,started_at,last_seen_at,watched_ms,play_method,state) VALUES(1,?,?,60000,'transcode','ended'),(1,?,?,30000,'direct_play','ended'),(1,?,?,1000,'weird','ended')`, now, now, now, now, now, now)
	mustExec(t, db, `INSERT INTO libraries(server_id,remote_id,name,kind,item_count,updated_at) VALUES(1,'a','Movies','movies',100,?),(1,'b','More','movies',NULL,?),(1,'c','X','strange',5,?)`, now, now, now)
	mustExec(t, db, `INSERT INTO notification_deliveries(ts,updated_at,trigger,status,channel_kind) VALUES(?,?,'play_started','sent','discord')`, now, now)
	id, err := is.Create(ctx, integrations.Input{Kind: "sonarr", Name: "TV", URL: "http://192.168.1.10:8989", Secrets: map[string]string{"api_key": "k"}})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE integrations SET status='warning', version='4.0', result='{"up":true,"stats":{"queue_items":5,"health_warnings":1},"issues":[]}', last_checked_at=?, last_duration_ms=120 WHERE id=?`, now, id)
	if _, err := is.Create(ctx, integrations.Input{Kind: "radarr", Name: "Off", URL: "http://h", Enabled: new(bool), Secrets: map[string]string{"api_key": "k"}}); err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	if err := c.Write(ctx, &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	samples, fams, err := promtext.Parse(strings.NewReader(out), true, 0)
	if err != nil {
		t.Fatalf("invalid exposition: %v\n%s", err, out)
	}
	for _, s := range samples {
		for _, l := range s.Labels {
			if !slices.Contains(allowedLabels, l.Name) {
				t.Errorf("%s has unreviewed label %q", s.Name, l.Name)
			}
		}
	}
	for _, f := range fams {
		if !strings.HasPrefix(f.Name, "waywatch_") && !strings.HasPrefix(f.Name, "go_") && !strings.HasPrefix(f.Name, "process_") {
			t.Errorf("unexpected family %s", f.Name)
		}
	}
	find := func(name string, labels ...string) (float64, bool) {
		for _, s := range samples {
			if s.Name != name {
				continue
			}
			match := true
			for i := 0; i < len(labels); i += 2 {
				if s.Label(labels[i]) != labels[i+1] {
					match = false
				}
			}
			if match {
				return s.Value, true
			}
		}
		return 0, false
	}
	expect := func(want float64, name string, labels ...string) {
		t.Helper()
		got, ok := find(name, labels...)
		if !ok || got != want {
			t.Errorf("%s%v = %v (found %v), want %v", name, labels, got, ok, want)
		}
	}
	expect(1, "waywatch_build_info", "version", "test")
	expect(1, "waywatch_server_info", "server_name", `Main "box"`, "version", "10.11.0")
	expect(1, "waywatch_server_up", "server_id", "1")
	expect(1, "waywatch_server_last_poll_success", "server_id", "1")
	expect(0.035, "waywatch_server_last_poll_duration_seconds", "server_id", "1")
	expect(3, "waywatch_server_polls_last_hour", "server_id", "1")
	expect(1, "waywatch_server_poll_failures_last_hour", "server_id", "1")
	expect(1, "waywatch_plays_total", "server_id", "1", "method", "transcode")
	expect(1, "waywatch_plays_total", "server_id", "1", "method", "unknown") // unexpected values fold into unknown
	expect(91, "waywatch_watched_seconds_total", "server_id", "1")
	expect(2, "waywatch_libraries", "library_kind", "movies")
	expect(100, "waywatch_library_items", "library_kind", "movies")
	expect(5, "waywatch_library_items", "library_kind", "other")
	expect(1, "waywatch_notification_deliveries_last_24h", "status", "sent", "channel_kind", "discord")
	expect(1, "waywatch_integration_up", "integration_name", "TV", "kind", "sonarr")
	expect(1, "waywatch_integration_status", "integration_name", "TV", "status", "warning")
	expect(0, "waywatch_integration_status", "integration_name", "TV", "status", "ok")
	expect(5, "waywatch_integration_queue_items", "integration_name", "TV")
	expect(0.12, "waywatch_integration_last_check_duration_seconds", "integration_name", "TV")
	expect(0, "waywatch_integration_enabled", "integration_name", "Off")
	if _, ok := find("waywatch_integration_up", "integration_name", "Off"); ok {
		t.Error("disabled integrations export no up/status series")
	}
	for _, name := range []string{"waywatch_database_size_bytes", "go_goroutines", "process_start_time_seconds", "go_memstats_alloc_bytes"} {
		if _, ok := find(name); !ok {
			t.Errorf("%s missing", name)
		}
	}
	for _, coll := range []string{"servers", "polls", "plays", "libraries", "notifications", "integrations"} {
		expect(1, "waywatch_metrics_collector_success", "collector", coll)
	}
}

func TestStatsNotExportedWhileDown(t *testing.T) {
	c, db, is := setup(t)
	ctx := context.Background()
	id, err := is.Create(ctx, integrations.Input{Kind: "sonarr", Name: "TV", URL: "http://h", Secrets: map[string]string{"api_key": "k"}})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE integrations SET status='error', result='{"up":false,"stats":{"queue_items":5},"issues":[]}' WHERE id=?`, id)
	var b strings.Builder
	if err := c.Write(ctx, &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "waywatch_integration_queue_items") {
		t.Fatal("last known statistics must not be exported while the service is down")
	}
	if !strings.Contains(b.String(), `waywatch_integration_up{integration_id="1",integration_name="TV",kind="sonarr"} 0`) {
		t.Fatalf("up=0 missing:\n%s", b.String())
	}
}

func mustExec(t *testing.T, db *database.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.W.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// TestEveryMetricIsDocumented keeps docs/prometheus.md in step with the
// collector: every family the collector can emit, and every integration
// statistic, must be listed there.
func TestEveryMetricIsDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "prometheus.md"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("metrics.go")
	if err != nil {
		t.Fatal(err)
	}
	names := regexp.MustCompile(`e\.(?:Gauge|Counter)\("([a-z_]+)"`).FindAllSubmatch(src, -1)
	if len(names) < 30 {
		t.Fatalf("found only %d metric names in metrics.go", len(names))
	}
	for _, m := range names {
		if strings.HasSuffix(string(m[1]), "_") {
			continue // prefix of the per-statistic families, checked below
		}
		if !strings.Contains(string(doc), "`"+string(m[1])+"`") {
			t.Errorf("%s is not documented in docs/prometheus.md", m[1])
		}
	}
	for _, s := range integrations.Stats() {
		if name := "waywatch_integration_" + string(s.Key); !strings.Contains(string(doc), "`"+name+"`") {
			t.Errorf("%s is not documented in docs/prometheus.md", name)
		}
	}
}
