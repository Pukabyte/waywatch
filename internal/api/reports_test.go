package api

import (
	"context"
	"encoding/json"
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
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/reports"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// newReportsEnv is newEnv plus the reports service.
func newReportsEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	hub := events.NewHub()
	st := servers.NewStore(db, box)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tr := sessions.NewTracker(st, sessions.NewStore(db), hub, log, sessions.DefaultConfig(), time.Hour, 4)
	nt := notify.NewService(db, box, hub, st, log, notify.Options{TLSCheckDelay: -1, BackoffBase: 50 * time.Millisecond})
	an := analytics.New(db)
	rp := reports.New(db, an, st, tr, nt, log, reports.Options{Tick: time.Hour})
	if err := nt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: an, Reports: rp, Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Log: log, Version: "test"})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		rp.Wait()
		tr.Wait()
		nt.Wait()
		db.Close()
	})
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}
}

func (c *client) rawResp(path string) (*http.Response, []byte) {
	c.e.t.Helper()
	req, _ := http.NewRequest("GET", c.e.srv.URL+path, nil)
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestReportsLifecycle(t *testing.T) {
	e := newReportsEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,title,item_type,user_name)
		VALUES(?,?,?,?,3600000,'direct_play','ended','completed','A <Film>','movie','alice')`, sid, start.UnixMilli(), start.Add(time.Hour).UnixMilli(), start.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var got []map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = append(got, body)
		mu.Unlock()
	}))
	defer hookSrv.Close()
	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "hook", "kind": "webhook", "secret": map[string]string{"url": hookSrv.URL + "/r"}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}

	var catalog struct {
		Sections []reports.SectionInfo
	}
	if code := a.do("GET", "/api/v1/reports/sections", nil, &catalog); code != 200 || len(catalog.Sections) != len(reports.Sections) {
		t.Fatalf("catalog: %d %+v", code, catalog)
	}
	var chans struct{ Channels []reports.ChannelRef }
	a.do("GET", "/api/v1/reports/channels", nil, &chans)
	if len(chans.Channels) != 1 || chans.Channels[0].Name != "hook" {
		t.Fatalf("channels %+v", chans)
	}

	in := map[string]any{"name": "Daily", "sections": []string{"summary", "top_movies"}, "server_ids": nil,
		"schedule": map[string]any{"frequency": "daily", "time": "07:30", "timezone": "UTC"}, "branding": map[string]any{"title": "Daily <digest>", "show_logo": true},
		"channel_ids": []int64{ch.ID}}
	var rep reports.Report
	if code := a.do("POST", "/api/v1/reports", in, &rep); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if rep.NextRunAt == nil || rep.Range != reports.PreviousDay || !rep.Enabled {
		t.Fatalf("created %+v", rep)
	}
	if code := a.do("POST", "/api/v1/reports", map[string]any{"name": "bad", "sections": []string{"nope"}}, nil); code != 400 {
		t.Fatalf("invalid create: %d", code)
	}

	var pv struct {
		HTML string
		Text string
		Data reports.Data
	}
	if code := a.do("POST", "/api/v1/reports/preview", in, &pv); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	if !strings.Contains(pv.HTML, "Daily &lt;digest&gt;") || !strings.Contains(pv.HTML, "A &lt;Film&gt;") || pv.Data.Summary == nil || pv.Data.Summary.Plays != 1 {
		t.Fatalf("preview %+v", pv.Data.Summary)
	}

	var run reports.Run
	if code := a.do("POST", "/api/v1/reports/"+itoa(rep.ID)+"/send", nil, &run); code != 200 || run.Status != reports.RunSent {
		t.Fatalf("send: %d %+v", code, run)
	}
	mu.Lock()
	if len(got) != 1 || got[0]["trigger"] != "scheduled_report" {
		t.Fatalf("webhook %v", got)
	}
	mu.Unlock()
	var runs struct{ Runs []reports.Run }
	a.do("GET", "/api/v1/reports/"+itoa(rep.ID)+"/runs", nil, &runs)
	if len(runs.Runs) != 1 || runs.Runs[0].Actor != "admin" {
		t.Fatalf("runs %+v", runs)
	}

	// Downloads.
	resp, body := a.rawResp("/api/v1/reports/" + itoa(rep.ID) + "/download?format=html")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "attachment; filename=\"waywatch-daily-") ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(string(body), "<!DOCTYPE html>") {
		t.Fatalf("html download: %d %v", resp.StatusCode, resp.Header)
	}
	resp, body = a.rawResp("/api/v1/reports/" + itoa(rep.ID) + "/download?format=csv&run_id=" + itoa(runs.Runs[0].ID))
	if resp.StatusCode != 200 || !strings.HasPrefix(string(body), "section,rank,label,metric,value") {
		t.Fatalf("csv download: %d %q", resp.StatusCode, body)
	}
	resp, body = a.rawResp("/api/v1/reports/" + itoa(rep.ID) + "/download?format=json")
	var doc reports.Data
	if resp.StatusCode != 200 || json.Unmarshal(body, &doc) != nil || doc.Version != reports.DataVersion {
		t.Fatalf("json download: %d", resp.StatusCode)
	}
	if resp, _ := a.rawResp("/api/v1/reports/" + itoa(rep.ID) + "/download?format=pdf"); resp.StatusCode != 400 {
		t.Fatalf("pdf: %d", resp.StatusCode)
	}

	// Send now is rate limited per report.
	codes := []int{}
	for i := 0; i < 3; i++ {
		codes = append(codes, a.do("POST", "/api/v1/reports/"+itoa(rep.ID)+"/send", nil, nil))
	}
	if codes[len(codes)-1] != 429 {
		t.Fatalf("send codes %v", codes)
	}

	// Viewers (built-in role) may view and download, not manage.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "viewer", "password": "viewer-password", "role_id": e.roleID(a, "viewer")}, nil)
	v := e.client()
	v.login("viewer", "viewer-password")
	var list struct{ Reports []reports.Report }
	if code := v.do("GET", "/api/v1/reports", nil, &list); code != 200 || len(list.Reports) != 1 {
		t.Fatalf("viewer list: %d %+v", code, list)
	}
	if code := v.do("POST", "/api/v1/reports", in, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	if code := v.do("GET", "/api/v1/reports/channels", nil, nil); code != 403 {
		t.Fatalf("viewer channels: %d", code)
	}
	if code := v.do("DELETE", "/api/v1/reports/"+itoa(rep.ID), nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}

	// Scoped accounts see only reports limited to their servers and cannot manage.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "scoped", "password": "scoped-password", "role_id": e.roleID(a, "admin"), "server_scope": []int64{sid}}, nil)
	sc := e.client()
	sc.login("scoped", "scoped-password")
	sc.do("GET", "/api/v1/reports", nil, &list)
	if len(list.Reports) != 0 {
		t.Fatalf("scoped sees all-server report: %+v", list)
	}
	if code := sc.do("GET", "/api/v1/reports/"+itoa(rep.ID), nil, nil); code != 404 {
		t.Fatalf("scoped get: %d", code)
	}
	if code := sc.do("POST", "/api/v1/reports", in, nil); code != 403 {
		t.Fatalf("scoped create: %d", code)
	}

	if code := a.do("DELETE", "/api/v1/reports/"+itoa(rep.ID), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code := a.do("GET", "/api/v1/reports/"+itoa(rep.ID), nil, nil); code != 404 {
		t.Fatalf("after delete: %d", code)
	}
}

func TestReportPermissionsSeeded(t *testing.T) {
	e := newReportsEnv(t)
	var perms string
	for _, role := range []string{"operator", "viewer"} {
		if err := e.db.R.QueryRow(`SELECT permissions FROM roles WHERE name=?`, role).Scan(&perms); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(perms, `"reports.view"`) || strings.Contains(perms, `"reports.manage"`) {
			t.Fatalf("%s permissions %s", role, perms)
		}
	}
	for _, p := range []auth.Permission{auth.PermReportsView, auth.PermReportsManage} {
		if !auth.ValidPermission(p) {
			t.Fatalf("%s not grantable", p)
		}
	}
}
