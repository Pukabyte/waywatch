package imports

import (
	"context"
	"encoding/json"
	"fmt"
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

func newHistoryServer(t *testing.T, e *testEnv, name string, kind providers.Kind) int64 {
	t.Helper()
	id, err := e.st.Create(context.Background(), servers.Input{Name: name, Provider: kind, URL: "http://192.0.2.10", APIKey: "k"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHistoryScheduleRequiresSupportedProvider(t *testing.T) {
	e := newTestEnv(t)
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: 1, Enabled: true}); err == nil {
		t.Fatal("unsupported schedule accepted")
	}
	for _, server := range []struct {
		name string
		kind providers.Kind
	}{{"Emby", providers.KindEmby}, {"Plex", providers.KindPlex}, {"Silo history", providers.KindSilo}} {
		id := newHistoryServer(t, e, server.name, server.kind)
		if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, IntervalSeconds: 600, TimeZone: "America/Los_Angeles"}); err != nil {
			t.Fatalf("%s: %v", server.kind, err)
		}
	}
	list, err := e.svc.ListHistorySchedules(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || !list[0].Enabled || list[0].IntervalSeconds != 600 || list[0].TimeZone != "America/Los_Angeles" {
		t.Fatalf("%+v", list)
	}
	id := list[0].ServerID
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, IntervalSeconds: 299}); err == nil {
		t.Fatal("short interval accepted")
	}
	if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true, TimeZone: "Mars/Olympus"}); err == nil {
		t.Fatal("bad timezone accepted")
	}
}

func TestHistorySchedulesRunLeastRecentlyStartedFirst(t *testing.T) {
	e := newTestEnv(t)
	older := newHistoryServer(t, e, "Older", providers.KindPlex)
	newer := newHistoryServer(t, e, "Newer", providers.KindSilo)
	for _, id := range []int64{older, newer} {
		if err := e.svc.SetHistorySchedule(e.ctx, HistorySchedule{ServerID: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.W.Exec(`UPDATE history_import_schedules SET last_started_at=? WHERE server_id=?`, 2, older); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`UPDATE history_import_schedules SET last_started_at=? WHERE server_id=?`, 3, newer); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListHistorySchedules(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ServerID != older || list[1].ServerID != newer {
		t.Fatalf("unexpected schedule order: %+v", list)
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

func TestScheduleKeepsCompletedPlexWatchWithoutStopTime(t *testing.T) {
	e := newTestEnv(t)
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	if _, err := e.db.W.Exec(`DELETE FROM import_rows WHERE import_id=?`, imp.ID); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(providers.HistoricalPlay{Source: "plex-history", UserID: "user", Item: providers.MediaItem{ID: "watched"}, StartedAt: e.svc.now().Add(-3 * time.Minute), StartApprox: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO import_rows(import_id,seq,source_key,server_key,user_key,user_id,item_id,started_at,data) VALUES(?,?,?,?,?,?,?,?,?)`, imp.ID, 1, "plex:watched", "server:2", "id:user", "user", "watched", e.svc.now().Add(-3*time.Minute).UnixMilli(), string(b)); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.removeUnsettled(e.ctx, imp.ID, map[[2]string]bool{}); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM import_rows WHERE import_id=?`, imp.ID); got != 1 {
		t.Fatalf("completed Plex watch was deferred: %d rows", got)
	}
	if err := e.svc.removeUnsettled(e.ctx, imp.ID, map[[2]string]bool{{normalizeID("user"), "watched"}: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM import_rows WHERE import_id=?`, imp.ID); got != 0 {
		t.Fatalf("active Plex pair was not deferred: %d rows", got)
	}
}

func TestScheduleDefersFreshPlexAndOtherMissingStopTimes(t *testing.T) {
	e := newTestEnv(t)
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	if _, err := e.db.W.Exec(`DELETE FROM import_rows WHERE import_id=?`, imp.ID); err != nil {
		t.Fatal(err)
	}
	for seq, play := range []providers.HistoricalPlay{
		{Source: "plex-history", UserID: "plex", Item: providers.MediaItem{ID: "fresh"}, StartedAt: e.svc.now().Add(-time.Minute)},
		{Source: "other-history", UserID: "other", Item: providers.MediaItem{ID: "missing-stop"}, StartedAt: e.svc.now().Add(-time.Hour)},
	} {
		b, err := json.Marshal(play)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.W.Exec(`INSERT INTO import_rows(import_id,seq,source_key,server_key,user_key,user_id,item_id,started_at,data) VALUES(?,?,?,?,?,?,?,?,?)`, imp.ID, seq+1, fmt.Sprintf("k%d", seq), "server:2", "id:"+play.UserID, play.UserID, play.Item.ID, play.StartedAt.UnixMilli(), string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.removeUnsettled(e.ctx, imp.ID, map[[2]string]bool{}); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM import_rows WHERE import_id=?`, imp.ID); got != 0 {
		t.Fatalf("unsettled rows were kept: %d", got)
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

func TestAutomaticProviderSchedulesCommitOnceAndDedupesRepeat(t *testing.T) {
	e := newTestEnv(t)
	id := newEmbyServer(t, e)
	trackerCtx, stopTracker := context.WithCancel(e.ctx)
	tracker := sessions.NewTracker(e.st, sessions.NewStore(e.db), events.NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)), sessions.DefaultConfig(), time.Millisecond, 4)
	if err := tracker.Start(trackerCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopTracker(); tracker.Wait() })
	waitOnline := func(serverID int64) {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			for _, x := range tracker.Snapshots() {
				if x.ServerID == serverID && x.Status == "online" {
					return
				}
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("server %d did not produce an online snapshot", serverID)
	}
	waitOnline(id)
	e.svc.UseTracker(tracker)
	start := e.svc.now().Add(-time.Hour)
	plexID := newHistoryServer(t, e, "Plex automatic", providers.KindPlex)
	tracker.Reload(plexID)
	waitOnline(plexID)
	for _, server := range []struct {
		id       int64
		kind     providers.Kind
		existing bool
	}{{id, providers.KindEmby, true}, {plexID, providers.KindPlex, true}, {2, providers.KindSilo, false}} {
		user := fmt.Sprintf("%s-user", server.kind)
		if server.existing {
			e.mediaUser(server.id, user, string(server.kind)+" user")
		}
		pullFake.mu.Lock()
		pullFake.plays = []providers.HistoricalPlay{{
			Key: string(server.kind) + ":test|" + user + "|movie", Source: string(server.kind) + "-history",
			UserID: user, UserName: string(server.kind) + " user", Item: providers.MediaItem{ID: "movie", Title: "Movie"},
			StartedAt: start, StoppedAt: start.Add(time.Minute), WatchedMS: 60000,
		}}
		if server.kind == providers.KindPlex {
			pullFake.plays[0].StoppedAt = time.Time{}
			pullFake.plays[0].StartApprox = true
		}
		pullFake.mu.Unlock()
		if err := e.svc.runHistorySchedule(e.ctx, server.id, "UTC"); err != nil {
			t.Fatalf("%s first run: %v", server.kind, err)
		}
		if got := e.count(`SELECT count(*) FROM plays WHERE server_id=?`, server.id); got != 1 {
			t.Fatalf("%s plays after first run = %d", server.kind, got)
		}
		if !server.existing && e.count(`SELECT count(*) FROM media_users WHERE server_id=? AND remote_id=?`, server.id, user) != 1 {
			t.Fatalf("%s did not create source user", server.kind)
		}
		if err := e.svc.runHistorySchedule(e.ctx, server.id, "UTC"); err != nil {
			t.Fatalf("%s repeat: %v", server.kind, err)
		}
		if got := e.count(`SELECT count(*) FROM plays WHERE server_id=?`, server.id); got != 1 {
			t.Fatalf("%s repeat created %d plays", server.kind, got)
		}
	}
}

// Plex reports when an item was marked watched, which is near the end of the
// play. A play Waywatch recorded live must not be imported a second time.
func TestPlexHistorySkipsPlaysRecordedLive(t *testing.T) {
	e := newTestEnv(t)
	plex := newHistoryServer(t, e, "Plex", providers.KindPlex)
	user, other := e.mediaUser(plex, "7", "Viewer"), e.mediaUser(plex, "8", "Other")
	start := e.svc.now().Add(-5 * time.Hour)
	live := func(u int64, item string, from, to time.Time) {
		t.Helper()
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,item_type,item_remote_id,title,state,started_at,last_seen_at,stopped_at)
			VALUES(?,?,'movie',?,'Movie','ended',?,?,?)`, plex, u, item, from.UnixMilli(), to.UnixMilli(), to.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	live(user, "10", start, start.Add(2*time.Hour))
	live(other, "11", start, start.Add(2*time.Hour))
	live(user, "12", start, start.Add(30*time.Minute))
	watched := start.Add(108 * time.Minute)
	play := func(item string, at time.Time) providers.HistoricalPlay {
		return providers.HistoricalPlay{Key: "plex:" + item, Source: "plex-history", UserID: "7",
			Item: providers.MediaItem{ID: item, Title: "Movie"}, StartedAt: at, StartApprox: true}
	}
	pullFake.mu.Lock()
	pullFake.plays = []providers.HistoricalPlay{
		play("10", watched), // the live play
		play("11", watched), // only somebody else watched it live
		play("12", watched), // a later play of the same item
		play("13", watched), // not seen live
	}
	pullFake.mu.Unlock()

	imp, err := e.svc.CreatePull(e.ctx, plex, Options{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusReady)
	p, err := e.svc.Preview(e.ctx, imp.ID, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	m := Mapping{DuplicateWindowMinutes: 5, SkipProbableDuplicates: true, DefaultUserAction: ActionSkip,
		Servers: []ServerDecision{{ServerKey: p.Servers[0].ServerKey, TargetServerID: &plex}},
		Users:   []UserDecision{{ServerKey: p.Users[0].ServerKey, UserKey: p.Users[0].UserKey, Action: ActionMap, MediaUserID: &user}}}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	if d, err := e.svc.Duplicates(e.ctx, imp.ID); err != nil || d.Checked != 4 || d.Probable != 1 {
		t.Fatalf("duplicates = %+v, %v", d, err)
	}
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusCommitted)
	for item, want := range map[string]int64{"10": 1, "11": 2, "12": 2, "13": 1} {
		if got := e.count(`SELECT count(*) FROM plays WHERE server_id=? AND item_remote_id=?`, plex, item); got != want {
			t.Errorf("item %s has %d plays, want %d", item, got, want)
		}
	}
}
