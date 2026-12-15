package privacy

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func TestNetwork(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.9":               "203.0.113.0/24",
		" 203.0.113.9 ":             "203.0.113.0/24",
		"203.0.113.9:8096":          "203.0.113.0/24",
		"::ffff:203.0.113.9":        "203.0.113.0/24",
		"2001:db8:1234:5678::1":     "2001:db8:1234::/48",
		"[2001:db8:1234:5678::1]:9": "2001:db8:1234::/48",
		"fe80::1%eth0":              "fe80::/48",
		"203.0.113.0/24":            "203.0.113.0/24",
		"10.0.0.0/8":                "10.0.0.0/8",
		"203.0.113.9/32":            "203.0.113.0/24",
		"":                          "",
		"not-an-address":            "",
		"host.example:80":           "",
	} {
		if got := Network(in); got != want {
			t.Errorf("Network(%q) = %q, want %q", in, got, want)
		}
		// Idempotent: truncating twice changes nothing.
		if got := Network(Network(in)); got != want {
			t.Errorf("Network twice (%q) = %q", in, got)
		}
	}
}

func newService(t *testing.T) (*Service, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db), db
}

func TestSettingsAndIngest(t *testing.T) {
	s, db := newService(t)
	ctx := context.Background()
	if got := s.Settings(ctx); got != Defaults() {
		t.Fatalf("defaults %+v", got)
	}
	if got := s.IngestAddress("203.0.113.9"); got != "203.0.113.9" {
		t.Fatalf("full: %q", got)
	}
	if err := s.Update(ctx, Settings{IPStorage: "everything", IPMasking: MaskHidden}); err == nil {
		t.Fatal("invalid storage accepted")
	}
	if err := s.Update(ctx, Settings{IPStorage: StoreTruncated, IPMasking: MaskNetwork}); err != nil {
		t.Fatal(err)
	}
	if got := s.IngestAddress("203.0.113.9"); got != "203.0.113.0/24" {
		t.Fatalf("truncated: %q", got)
	}
	// A fresh service reads the stored settings.
	if got := New(db).Settings(ctx); got.IPStorage != StoreTruncated || got.IPMasking != MaskNetwork {
		t.Fatalf("reloaded %+v", got)
	}
	_ = s.Update(ctx, Settings{IPStorage: StoreNone, IPMasking: MaskHidden})
	if got := s.IngestAddress("203.0.113.9"); got != "" {
		t.Fatalf("none: %q", got)
	}
	// Unknown stored values fall back per field.
	_, _ = db.W.Exec(`UPDATE settings SET value='{"ip_storage":"later","ip_masking":"network"}' WHERE key='privacy'`)
	if got := New(db).Settings(ctx); got.IPStorage != StoreFull || got.IPMasking != MaskNetwork {
		t.Fatalf("fallback %+v", got)
	}
}

func TestViewer(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if got := s.Viewer(ctx, true)("203.0.113.9"); got != "203.0.113.9" {
		t.Fatalf("permitted viewer got %q", got)
	}
	if got := s.Viewer(ctx, false)("203.0.113.9"); got != "" {
		t.Fatalf("hidden got %q", got)
	}
	_ = s.Update(ctx, Settings{IPStorage: StoreFull, IPMasking: MaskNetwork})
	if got := s.Viewer(ctx, false)("203.0.113.9"); got != "203.0.113.0/24" {
		t.Fatalf("network got %q", got)
	}
}

type fixture struct {
	s1, s2         int64
	alice, bob     int64
	shared, solo   int64
	aliceOnlyPhone int64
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

// seed creates two servers; alice has plays on s1 (days 1..4) and an active
// play; bob has plays on s1 and s2. Each play has two events.
func seed(t *testing.T, db *database.DB) fixture {
	var f fixture
	f.s1 = exec(t, db, `INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('one','jellyfin','http://a',x'00',0,0)`)
	f.s2 = exec(t, db, `INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('two','emby','http://b',x'00',0,0)`)
	f.alice = exec(t, db, `INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at,last_activity_at) VALUES(?,?,?,0,0,4000)`, f.s1, "a", "alice")
	f.bob = exec(t, db, `INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,?,?,0,0)`, f.s1, "b", "bob")
	bob2 := exec(t, db, `INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,?,?,0,0)`, f.s2, "b", "bob")
	f.shared = exec(t, db, `INSERT INTO devices(server_id,remote_id,name,last_user_id,first_seen_at,last_seen_at) VALUES(?,?,?,?,0,0)`, f.s1, "tv", "TV", f.alice)
	f.aliceOnlyPhone = exec(t, db, `INSERT INTO devices(server_id,remote_id,name,last_user_id,first_seen_at,last_seen_at) VALUES(?,?,?,?,0,0)`, f.s1, "ph", "Phone", f.alice)
	f.solo = exec(t, db, `INSERT INTO devices(server_id,remote_id,name,last_user_id,first_seen_at,last_seen_at) VALUES(?,?,?,?,0,0)`, f.s1, "tab", "Tablet", f.bob)
	play := func(server, user int64, device any, started int64, state, ip string) {
		id := exec(t, db, `INSERT INTO plays(server_id,media_user_id,device_id,started_at,last_seen_at,state,ip_address) VALUES(?,?,?,?,?,?,?)`,
			server, user, device, started, started, state, ip)
		exec(t, db, `INSERT INTO play_events(play_id,ts,kind) VALUES(?,?,'start'),(?,?,'stop')`, id, started, id, started+1)
	}
	for d := int64(1); d <= 4; d++ {
		play(f.s1, f.alice, f.aliceOnlyPhone, d*1000, "ended", "203.0.113.9")
	}
	play(f.s1, f.alice, f.shared, 5000, "playing", "203.0.113.9")
	play(f.s1, f.bob, f.shared, 2000, "ended", "")
	play(f.s1, f.bob, f.solo, 3000, "ended", "198.51.100.7")
	play(f.s2, bob2, nil, 2500, "ended", "198.51.100.7")
	return f
}

func p64(v int64) *int64 { return &v }

// Previews match what is actually deleted, for every kind of filter.
func TestDeleteHistoryPreviewMatchesDeletion(t *testing.T) {
	cases := []struct {
		name          string
		filter        func(fixture) HistoryFilter
		plays, active int64
	}{
		{"server", func(f fixture) HistoryFilter { return HistoryFilter{ServerID: &f.s1} }, 6, 1},
		{"user", func(f fixture) HistoryFilter { return HistoryFilter{UserID: &f.alice} }, 4, 1},
		{"date range", func(f fixture) HistoryFilter { return HistoryFilter{From: p64(2000), To: p64(3000)} }, 3, 0},
		{"user and range", func(f fixture) HistoryFilter { return HistoryFilter{UserID: &f.alice, From: p64(3000)} }, 2, 1},
		{"scope", func(f fixture) HistoryFilter { return HistoryFilter{From: p64(0), Scope: []int64{f.s2}} }, 1, 0},
		{"empty scope", func(f fixture) HistoryFilter { return HistoryFilter{From: p64(0), Scope: []int64{}} }, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newService(t)
			ctx := context.Background()
			f := seed(t, db)
			filter := tc.filter(f)
			pv, err := s.PreviewHistory(ctx, filter)
			if err != nil {
				t.Fatal(err)
			}
			if pv.Plays != tc.plays || pv.Events != 2*tc.plays || pv.Active != tc.active {
				t.Fatalf("preview %+v", pv)
			}
			total := count(t, db, `SELECT COUNT(*) FROM plays`)
			done, err := s.DeleteHistory(ctx, filter)
			if err != nil {
				t.Fatal(err)
			}
			if done.Plays != pv.Plays || done.Events != pv.Events || done.WithIP != pv.WithIP {
				t.Fatalf("deleted %+v, previewed %+v", done, pv)
			}
			if left := count(t, db, `SELECT COUNT(*) FROM plays`); left != total-pv.Plays {
				t.Fatalf("left %d of %d after deleting %d", left, total, pv.Plays)
			}
			if n := count(t, db, `SELECT COUNT(*) FROM plays WHERE state<>'ended'`); n != 1 {
				t.Fatal("an active play was deleted")
			}
			if after, _ := s.PreviewHistory(ctx, filter); after.Plays != 0 {
				t.Fatalf("matching plays remain: %+v", after)
			}
		})
	}
	s, _ := newService(t)
	if _, err := s.PreviewHistory(context.Background(), HistoryFilter{}); !errors.Is(err, ErrNoCriteria) {
		t.Fatalf("empty filter: %v", err)
	}
}

func TestForgetUser(t *testing.T) {
	s, db := newService(t)
	ctx := context.Background()
	f := seed(t, db)
	if _, err := s.PreviewForget(ctx, f.alice, []int64{f.s2}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out of scope: %v", err)
	}
	if _, err := s.PreviewForget(ctx, 999, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	pv, err := s.PreviewForget(ctx, f.alice, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The TV is shared with bob (and alice's active play uses it), so only the phone goes.
	if pv.Plays != 4 || pv.Events != 8 || pv.WithIP != 4 || pv.Devices != 1 || pv.Active != 1 || pv.UserName != "alice" {
		t.Fatalf("preview %+v", pv)
	}
	done, err := s.ForgetUser(ctx, f.alice, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Plays != pv.Plays || done.Devices != pv.Devices || done.Events != pv.Events {
		t.Fatalf("done %+v preview %+v", done, pv)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM devices WHERE id=?`, f.aliceOnlyPhone); n != 0 {
		t.Fatal("exclusive device kept")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM devices WHERE id IN (?,?)`, f.shared, f.solo); n != 2 {
		t.Fatal("shared or unrelated device deleted")
	}
	// The media user entry stays, so inventory sync does not announce them again.
	if n := count(t, db, `SELECT COUNT(*) FROM media_users WHERE id=?`, f.alice); n != 1 {
		t.Fatal("media user entry deleted")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM plays WHERE media_user_id=? AND state='ended'`, f.alice); n != 0 {
		t.Fatal("finished plays remain")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM plays WHERE media_user_id=?`, f.bob); n != 2 {
		t.Fatal("another user's plays were deleted")
	}
}
