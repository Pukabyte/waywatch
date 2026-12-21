package imports

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

func newEmbyServer(t *testing.T, e *testEnv) int64 {
	t.Helper()
	id, err := e.st.Create(context.Background(), servers.Input{Name: "Emby", Provider: providers.KindEmby, URL: "http://192.0.2.9:8096", APIKey: "k"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHistoryScheduleRequiresExplicitEmbyConfiguration(t *testing.T) {
	e := newTestEnv(t)
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: 1, Enabled: true}); err == nil {
		t.Fatal("non-Emby schedule accepted")
	}
	id := newEmbyServer(t, e)
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, IntervalSeconds: 600, TimeZone: "America/Los_Angeles"}); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListHistorySchedules(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Enabled || list[0].IntervalSeconds != 600 || list[0].TimeZone != "America/Los_Angeles" {
		t.Fatalf("%+v", list)
	}
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, IntervalSeconds: 299}); err == nil {
		t.Fatal("short interval accepted")
	}
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, TimeZone: "Mars/Olympus"}); err == nil {
		t.Fatal("bad timezone accepted")
	}
}

func stageScheduleRow(t *testing.T, e *testEnv, id, seq int64, user, item string, stopped time.Time) {
	t.Helper()
	b, err := json.Marshal(providers.HistoricalPlay{UserID: user, Item: providers.MediaItem{ID: item}, StartedAt: stopped.Add(-time.Minute), StoppedAt: stopped})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO import_rows(import_id,seq,source_key,server_key,user_key,user_id,item_id,started_at,data) VALUES(?,?,?,?,?,?,?,?,?)`, id, seq, "k"+item, "server:2", "id:"+user, user, item, stopped.UnixMilli(), string(b)); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleDefersOnlyActiveItemAndUnsettledRows(t *testing.T) {
	e := newTestEnv(t)
	now := e.svc.now()
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	// Replace the fake source rows with three rows whose stop times we control.
	if _, err := e.db.W.Exec(`DELETE FROM import_rows WHERE import_id=?`, imp.ID); err != nil {
		t.Fatal(err)
	}
	stageScheduleRow(t, e, imp.ID, 1, "same-user", "watching", now.Add(-time.Hour))
	stageScheduleRow(t, e, imp.ID, 2, "same-user", "finished-other-item", now.Add(-time.Hour))
	stageScheduleRow(t, e, imp.ID, 3, "other-user", "recent", now.Add(-time.Minute))
	if err := e.svc.removeUnsettled(e.ctx, imp.ID, map[[2]string]bool{{normalizeID("same-user"), "watching"}: true}); err != nil {
		t.Fatal(err)
	}
	var got []string
	rows, err := e.db.R.Query(`SELECT item_id FROM import_rows WHERE import_id=? ORDER BY seq`, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			t.Fatal(err)
		}
		got = append(got, x)
	}
	rows.Close()
	if len(got) != 1 || got[0] != "finished-other-item" {
		t.Fatalf("kept %v", got)
	}
}

func TestScheduleFilterFailsClosedForMissingActiveIdentity(t *testing.T) {
	e := newTestEnv(t)
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	if err := e.svc.removeUnsettled(e.ctx, imp.ID, nil); err == nil {
		t.Fatal("missing session identity accepted")
	}
}

func TestAutomaticEmbyScheduleCommitsOnceAndDedupesRepeat(t *testing.T) {
	e := newTestEnv(t)
	id := newEmbyServer(t, e)
	user := "11111111111111111111111111111111"
	e.mediaUser(id, user, "Emby user")
	trackerCtx, stopTracker := context.WithCancel(e.ctx)
	tracker := sessions.NewTracker(e.st, sessions.NewStore(e.db), events.NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)), sessions.DefaultConfig(), time.Millisecond, 4)
	if err := tracker.Start(trackerCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopTracker(); tracker.Wait() })
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, x := range tracker.Snapshots() {
			if x.ServerID == id && x.Status == "online" {
				goto trackerReady
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Emby tracker did not produce an online snapshot")
trackerReady:
	e.svc.UseTracker(tracker)
	start := e.svc.now().Add(-time.Hour)
	pullFake.mu.Lock()
	pullFake.plays = []providers.HistoricalPlay{{
		Key: "pr:test|" + user + "|movie", Source: "emby-playback-reporting",
		UserID: user, UserName: "Emby user", Item: providers.MediaItem{ID: "movie", Title: "Movie"},
		StartedAt: start, StoppedAt: start.Add(time.Minute), WatchedMS: 60000,
	}}
	pullFake.mu.Unlock()
	if err := e.svc.runEmbySchedule(e.ctx, id, "UTC"); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM plays WHERE server_id=?`, id); got != 1 {
		t.Fatalf("plays after first run = %d", got)
	}
	if err := e.svc.runEmbySchedule(e.ctx, id, "UTC"); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM plays WHERE server_id=?`, id); got != 1 {
		t.Fatalf("repeat created %d plays", got)
	}
}
