package benchdata

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func TestGenerateIsLabelledAndConsistent(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	spec := Spec{Servers: 3, UsersPerServer: 20, Plays: 3000, ActivePlays: 7, Days: 120, Now: now, Seed: 7}
	res, err := Generate(ctx, db, spec)
	if err != nil {
		t.Fatal(err)
	}
	if res.Plays != 3007 || len(res.ServerIDs) != 3 || res.Users != 60 {
		t.Fatalf("unexpected counts: %+v", res)
	}
	label, err := Load(ctx, db)
	if err != nil || label == nil || !label.Synthetic || label.Now != now.UnixMilli() {
		t.Fatalf("dataset is not labelled as synthetic: %+v %v", label, err)
	}

	var plays, ended, active, bad, outside, events int64
	q := func(dst *int64, sql string, args ...any) {
		t.Helper()
		if err := db.R.QueryRow(sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(&plays, `SELECT COUNT(*) FROM plays`)
	q(&ended, `SELECT COUNT(*) FROM plays WHERE state='ended' AND stopped_at IS NOT NULL AND outcome IS NOT NULL`)
	q(&active, `SELECT COUNT(*) FROM plays WHERE state<>'ended' AND stopped_at IS NULL`)
	q(&bad, `SELECT COUNT(*) FROM plays WHERE stopped_at < started_at OR watched_ms < 0 OR last_seen_at < started_at`)
	q(&outside, `SELECT COUNT(*) FROM plays WHERE started_at < ? OR started_at >= ?`, now.AddDate(0, 0, -121).UnixMilli(), now.UnixMilli())
	q(&events, `SELECT COUNT(*) FROM play_events`)
	if plays != 3007 || ended != 3000 || active != 7 || bad != 0 || outside != 0 {
		t.Fatalf("plays=%d ended=%d active=%d bad=%d outside=%d", plays, ended, active, bad, outside)
	}
	if events != res.Events || events < 2*3000 {
		t.Fatalf("events=%d (reported %d)", events, res.Events)
	}

	// Same seed, same data.
	db2, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if _, err := Generate(ctx, db2, spec); err != nil {
		t.Fatal(err)
	}
	var a, b int64
	q(&a, `SELECT SUM(watched_ms + started_at % 1000003) FROM plays`)
	if err := db2.R.QueryRow(`SELECT SUM(watched_ms + started_at % 1000003) FROM plays`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("generation is not deterministic: %d != %d", a, b)
	}
}
