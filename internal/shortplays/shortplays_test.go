package shortplays

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func TestApplySortsPlaysBothWays(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'s','silo','http://h',x'00',0,0)`); err != nil {
		t.Fatal(err)
	}
	const hour = 3_600_000
	plays := []struct {
		name                       string
		duration, stopped, watched any
		state, outcome             string
		at30, at60                 string
	}{
		{"0 s watched, open for an hour", hour, hour, 0, "ended", "abandoned", "short", "short"},
		{"29.9 s", hour, 29_900, 29_900, "ended", "abandoned", "short", "short"},
		{"30 s", hour, 30_000, 30_000, "ended", "abandoned", "ended", "short"},
		{"60 s", hour, 60_000, 60_000, "ended", "estimated", "ended", "ended"},
		{"completed clip", 10_000, 10_000, 10_000, "ended", "completed", "ended", "ended"},
		{"live TV without a position", nil, hour, 0, "ended", "unknown", "ended", "ended"},
		{"live TV opened briefly", nil, 5_000, 0, "ended", "unknown", "short", "short"},
		{"import without times", hour, nil, 0, "ended", "unknown", "ended", "ended"},
		{"still playing", hour, nil, 0, "playing", "", "playing", "playing"},
	}
	for i, p := range plays {
		if _, err := db.W.Exec(`INSERT INTO plays(id,server_id,started_at,stopped_at,last_seen_at,media_duration_ms,watched_ms,state,outcome) VALUES(?,1,0,?,0,?,?,?,NULLIF(?,''))`,
			i*batchIDs+1, p.stopped, p.duration, p.watched, p.state, p.outcome); err != nil {
			t.Fatal(err)
		}
	}
	check := func(label string, want func(i int) string) {
		t.Helper()
		for i, p := range plays {
			var got string
			if err := db.R.QueryRow(`SELECT state FROM plays WHERE id=?`, i*batchIDs+1).Scan(&got); err != nil || got != want(i) {
				t.Errorf("%s, %s: state %q, want %q (%v)", label, p.name, got, want(i), err)
			}
		}
	}
	s := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if v, err := s.MinSeconds(ctx); err != nil || v != DefaultMinSeconds {
		t.Fatalf("default = %d, %v", v, err)
	}
	apply := func() {
		t.Helper()
		if err := s.Apply(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	check("default", func(i int) string { return plays[i].at30 })
	for _, step := range []struct {
		min  int
		want func(i int) string
	}{
		{60, func(i int) string { return plays[i].at60 }},
		{30, func(i int) string { return plays[i].at30 }},
		{0, func(i int) string { return plays[i].state }},
	} {
		if err := s.SetMinSeconds(ctx, step.min); err != nil {
			t.Fatal(err)
		}
		apply()
		check("changed", step.want)
	}
}
