package imports

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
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
