package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

var testNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func newManager(t *testing.T) (*Manager, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := NewManager(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Now = func() time.Time { return testNow }
	m.BatchPause = 0
	return m, db
}

func exec(t *testing.T, db *database.DB, q string, args ...any) int64 {
	t.Helper()
	res, err := db.W.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func count(t *testing.T, db *database.DB, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.R.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func addServer(t *testing.T, db *database.DB) int64 {
	return exec(t, db, `INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('s','jellyfin','http://h',x'00',0,0)`)
}

func addPlay(t *testing.T, db *database.DB, server, started int64, state, ip string) int64 {
	id := exec(t, db, `INSERT INTO plays(server_id,started_at,last_seen_at,state,ip_address,title) VALUES(?,?,?,?,?,'x')`,
		server, started, started, state, ip)
	exec(t, db, `INSERT INTO play_events(play_id,ts,kind) VALUES(?,?,'start')`, id, started)
	return id
}

func days(n int) *int { return &n }

func ms(d time.Duration) int64 { return testNow.Add(-d).UnixMilli() }

func TestRegisterRejectsInvalidPolicies(t *testing.T) {
	cases := map[string]Policy{
		"duplicate":        {Key: "plays", Label: "x", Table: "plays", Column: "started_at"},
		"bad key":          {Key: "Bad Key", Label: "x", Table: "t", Column: "c"},
		"no label":         {Key: "x1", Table: "t", Column: "c"},
		"bad identifier":   {Key: "x2", Label: "x", Table: "t; DROP", Column: "c"},
		"no functions":     {Key: "x3", Label: "x"},
		"max without days": {Key: "x4", Label: "x", MaxDays: 10, Table: "t", Column: "c"},
		"default over max": {Key: "x5", Label: "x", DefaultDays: 20, MaxDays: 10, Table: "t", Column: "c"},
		"unknown action":   {Key: "x6", Label: "x", Action: "shred", Table: "t", Column: "c"},
		"owner not fixed":  {Key: "x7", Label: "x", DefaultDays: 1, OwnerPrunes: true},
		"owner no period":  {Key: "x8", Label: "x", Fixed: true, OwnerPrunes: true},
		"owner with table": {Key: "x9", Label: "x", DefaultDays: 1, Fixed: true, OwnerPrunes: true, Table: "t", Column: "c"},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("Register accepted an invalid policy")
				}
			}()
			Register(p)
		})
	}
	if _, ok := Lookup("x1"); ok {
		t.Fatal("rejected policy was registered")
	}
}

// Defaults never delete history; only noisy operational data has a period.
func TestDefaultsKeepHistoryForever(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	addPlay(t, db, sid, ms(5*365*24*time.Hour), "ended", "203.0.113.9")
	exec(t, db, `INSERT INTO audit_log(ts,actor,action,ip) VALUES(?,?,?,?)`, ms(5*365*24*time.Hour), "a", "x", "198.51.100.1")
	exec(t, db, `INSERT INTO server_checks(server_id,ts,ok) VALUES(?,?,1)`, sid, ms(91*24*time.Hour))
	exec(t, db, `INSERT INTO server_checks(server_id,ts,ok) VALUES(?,?,1)`, sid, ms(89*24*time.Hour))

	ps, err := m.Policies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Key == "server_checks" && (p.Due == nil || *p.Due != 1) {
			t.Fatalf("server_checks due = %v", p.Due)
		}
		if p.Key == "plays" && (p.Days != 0 || *p.Due != 0) {
			t.Fatalf("plays default %+v", p)
		}
	}
	rep, err := m.Run(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM plays WHERE ip_address<>''`); n != 1 {
		t.Fatalf("default run touched history: %d plays with IP", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM audit_log WHERE ip<>''`); n != 1 {
		t.Fatal("default run touched the audit log")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM server_checks`); n != 1 {
		t.Fatalf("server_checks left = %d, want 1", n)
	}
	last, err := m.LastRun(ctx)
	if err != nil || last == nil || last.StartedAt != rep.StartedAt || last.Trigger != "manual" {
		t.Fatalf("last run %+v %v", last, err)
	}
}

// Rows exactly at the cutoff are kept; one millisecond older is pruned.
// Plays still in progress are never pruned.
func TestPruneBoundaries(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	cutoff := ms(10 * 24 * time.Hour)
	older := addPlay(t, db, sid, cutoff-1, "ended", "")
	atCutoff := addPlay(t, db, sid, cutoff, "ended", "")
	newer := addPlay(t, db, sid, cutoff+1, "ended", "")
	active := addPlay(t, db, sid, cutoff-5*retentionDay, "playing", "")

	if _, err := m.Update(ctx, map[string]*int{"plays": days(10)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int64{older: 0, atCutoff: 1, newer: 1, active: 1} {
		if got := count(t, db, `SELECT COUNT(*) FROM plays WHERE id=?`, id); got != want {
			t.Fatalf("play %d: got %d want %d", id, got, want)
		}
	}
	// The event timeline of the deleted play cascades.
	if got := count(t, db, `SELECT COUNT(*) FROM play_events WHERE play_id=?`, older); got != 0 {
		t.Fatal("events of a pruned play remain")
	}
}

const retentionDay = DayMS

// Pruning works in bounded batches until nothing is left.
func TestBatches(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	for i := 0; i < 10; i++ {
		exec(t, db, `INSERT INTO server_checks(server_id,ts,ok) VALUES(?,?,1)`, sid, ms(100*24*time.Hour)+int64(i))
	}
	exec(t, db, `INSERT INTO server_checks(server_id,ts,ok) VALUES(?,?,1)`, sid, ms(time.Hour))
	m.BatchSize = 3
	rep, err := m.Run(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	var res *Result
	for i := range rep.Results {
		if rep.Results[i].Key == "server_checks" {
			res = &rep.Results[i]
		}
	}
	if res == nil || res.Affected != 10 || res.Batches != 4 {
		t.Fatalf("result %+v", res)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM server_checks`); n != 1 {
		t.Fatalf("left %d", n)
	}
}

func TestShorteningNeedsConfirmation(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	addPlay(t, db, sid, ms(40*24*time.Hour), "ended", "203.0.113.9")
	addPlay(t, db, sid, ms(time.Hour), "ended", "203.0.113.9")

	_, err := m.Update(ctx, map[string]*int{"plays": days(30)}, false)
	var ce *ConfirmationError
	if !errors.As(err, &ce) || len(ce.Changes) != 1 || ce.Changes[0].Due != 1 || !ce.Changes[0].Shorter {
		t.Fatalf("want confirmation error with preview, got %v %+v", err, ce)
	}
	// Nothing was saved.
	ps, _ := m.Policies(ctx)
	for _, p := range ps {
		if p.Key == "plays" && (p.Days != 0 || p.Customized) {
			t.Fatalf("unconfirmed change saved: %+v", p)
		}
	}
	// The preview endpoint shows the same without saving.
	pv, err := m.Preview(ctx, map[string]*int{"plays": days(30), "ip_addresses": days(1)})
	if err != nil || len(pv) != 2 || pv[0].Due != 1 || pv[1].Due != 1 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if _, err := m.Update(ctx, map[string]*int{"plays": days(30)}, true); err != nil {
		t.Fatal(err)
	}
	// Lengthening, or shortening when nothing is due, needs no confirmation.
	if _, err := m.Update(ctx, map[string]*int{"plays": days(60)}, false); err != nil {
		t.Fatalf("lengthen: %v", err)
	}
	if _, err := m.Update(ctx, map[string]*int{"audit_log": days(365)}, false); err != nil {
		t.Fatalf("shorten with nothing due: %v", err)
	}
	// Reset to default.
	if _, err := m.Update(ctx, map[string]*int{"plays": nil}, false); err != nil {
		t.Fatal(err)
	}
	ps, _ = m.Policies(ctx)
	for _, p := range ps {
		if p.Key == "plays" && (p.Days != 0 || p.Customized) {
			t.Fatalf("reset failed: %+v", p)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM plays`); n != 2 {
		t.Fatal("updating policies deleted rows")
	}
}

func TestValidation(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	for name, ch := range map[string]map[string]*int{
		"unknown":          {"nope": days(1)},
		"negative":         {"plays": days(-1)},
		"too long":         {"plays": days(MaxDays + 1)},
		"under minimum":    {"audit_log": days(7)},
		"forever over max": {"notification_deliveries": days(0)},
		"over max":         {"notifications_inapp": days(120)},
		"fixed":            {"auth_sessions": days(5)},
	} {
		if _, err := m.Update(ctx, ch, true); !errors.As(err, new(*ValidationError)) {
			t.Errorf("%s: want validation error, got %v", name, err)
		}
	}
}

// IP retention blanks addresses and keeps the rows.
func TestIPRetentionClearsAddresses(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	oldPlay := addPlay(t, db, sid, ms(40*24*time.Hour), "ended", "203.0.113.9")
	newPlay := addPlay(t, db, sid, ms(time.Hour), "ended", "203.0.113.10")
	exec(t, db, `INSERT INTO audit_log(ts,actor,action,ip) VALUES(?,?,?,?)`, ms(40*24*time.Hour), "a", "x", "198.51.100.1")
	if _, err := m.Update(ctx, map[string]*int{"ip_addresses": days(30)}, true); err != nil {
		t.Fatal(err)
	}
	m.BatchSize = 1 // spans the plays and audit statements
	if _, err := m.Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	var ip string
	_ = db.R.QueryRow(`SELECT ip_address FROM plays WHERE id=?`, oldPlay).Scan(&ip)
	if ip != "" {
		t.Fatalf("old address kept: %q", ip)
	}
	_ = db.R.QueryRow(`SELECT ip_address FROM plays WHERE id=?`, newPlay).Scan(&ip)
	if ip != "203.0.113.10" {
		t.Fatalf("recent address changed: %q", ip)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM plays`); n != 2 {
		t.Fatal("IP retention deleted plays")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM audit_log WHERE ip<>''`); n != 0 {
		t.Fatal("audit address kept")
	}
}

func TestLibrarySnapshotsByDay(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	lib := exec(t, db, `INSERT INTO libraries(server_id,remote_id,name,updated_at) VALUES(?,'l','Films',0)`, sid)
	for _, d := range []string{"2026-04-30", "2026-05-01", "2026-05-02"} {
		exec(t, db, `INSERT INTO library_snapshots(library_id,day,item_count) VALUES(?,?,1)`, lib, d)
	}
	// 31 days before 2026-06-01 12:00 is 2026-05-01: that day is kept.
	if _, err := m.Update(ctx, map[string]*int{"library_snapshots": days(31)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM library_snapshots`); n != 2 {
		t.Fatalf("snapshots left %d", n)
	}
}

func TestCompactEnablesIncrementalVacuum(t *testing.T) {
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	// Hold a read transaction open, as the dashboard would.
	tx, err := db.R.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM plays`).Scan(&n)
	_ = tx.Rollback()

	_, after, err := m.Compact(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.AutoVacuum != "incremental" {
		t.Fatalf("auto_vacuum = %s", after.AutoVacuum)
	}
	pad := make([]byte, 2000)
	for i := 0; i < 400; i++ {
		exec(t, db, `INSERT INTO server_checks(server_id,ts,ok,error) VALUES(?,?,0,?)`, sid, ms(200*24*time.Hour), string(pad))
	}
	rep, err := m.Run(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if rep.ReclaimedBytes <= 0 {
		t.Fatalf("nothing reclaimed: %+v", rep)
	}
	st, err := m.Storage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.FreeBytes != 0 || len(st.Tables) == 0 {
		t.Fatalf("storage %+v", st)
	}
}

func TestConcurrentRunsRefused(t *testing.T) {
	m, _ := newManager(t)
	m.busy.Lock()
	defer m.busy.Unlock()
	if _, err := m.Run(context.Background(), "manual"); !errors.Is(err, ErrRunning) {
		t.Fatalf("got %v", err)
	}
	if _, _, err := m.Compact(context.Background()); !errors.Is(err, ErrRunning) {
		t.Fatalf("got %v", err)
	}
}

// A policy its module prunes is listed but never pruned by the job.
func TestOwnerPrunedPolicyIsListedNotPruned(t *testing.T) {
	Register(Policy{Key: "test.owner_pruned", Label: "Owner pruned", Group: "Test", DefaultDays: 1, Fixed: true, OwnerPrunes: true,
		Note: "Pruned hourly by its module."})
	m, db := newManager(t)
	ctx := context.Background()
	sid := addServer(t, db)
	exec(t, db, `INSERT INTO server_checks(server_id,ts,ok) VALUES(?,?,1)`, sid, ms(91*24*time.Hour))

	ps, err := m.Policies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, p := range ps {
		if p.Key == "test.owner_pruned" {
			found = true
			if !p.Fixed || p.Days != 1 || p.Due == nil || *p.Due != 0 {
				t.Fatalf("owner-pruned state %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("owner-pruned policy not listed")
	}
	if _, err := m.Update(ctx, map[string]*int{"test.owner_pruned": days(5)}, true); err == nil {
		t.Fatal("owner-pruned policy accepted a change")
	}
	rep, err := m.Run(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Key == "test.owner_pruned" {
			t.Fatalf("run pruned an owner-pruned policy: %+v", r)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM server_checks`); n != 0 {
		t.Fatalf("other policies not run: %d checks left", n)
	}
}
