package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// TestOverviewMatchesReference compares Overview (ids first, plays read in
// parallel parts) with the previous single-query implementation kept below
// as overviewReference (with one difference, see tieBreak), on a synthetic dataset large enough to be truncated
// at maxOverviewPlays and read in several parts, with plays that start at
// the same instant, for several windows and server filters.
func TestOverviewMatchesReference(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 3, UsersPerServer: 30, Plays: 24000, ActivePlays: 20, Days: 20, Now: now, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.ServerIDs
	// Plays starting at the same instant, on one server and across servers,
	// some with stalls, a transcode and a server outage.
	for i := range 40 {
		at := now.Add(-time.Duration(i*11) * time.Hour).UnixMilli()
		for k := range 4 {
			r, err := db.W.Exec(`INSERT INTO plays(server_id,user_name,title,client,device_name,started_at,stopped_at,last_seen_at,play_method,video_decision,transcode_reasons,state,outcome,end_reason)
				VALUES(?,'tie','Same Time','Web','TV',?,?,?,'transcode','transcode','["ContainerBitrateExceedsLimit"]','ended','completed',?)`,
				sid[k%len(sid)], at, at+3_600_000, at+3_600_000, []string{"stopped", "server_offline"}[k%2])
			if err != nil {
				t.Fatal(err)
			}
			id, _ := r.LastInsertId()
			for j := range k {
				if _, err := db.W.Exec(`INSERT INTO play_events(play_id,ts,kind,position_ms,details) VALUES(?,?,?,?,'{}')`,
					id, at+int64(j+1)*60_000, []string{"stall_suspected", "gap", "method_change"}[j%3], 1000); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	s := NewService(db, events.NewHub(), servers.NewStore(db, box), slog.New(slog.NewTextHandler(io.Discard, nil)), "test", Options{})
	filters := []OverviewFilter{{From: now.AddDate(0, 0, -1).UnixMilli(), To: now.UnixMilli()}}
	for _, days := range []int{7, 25} {
		base := OverviewFilter{From: now.AddDate(0, 0, -days).UnixMilli(), To: now.Add(time.Hour).UnixMilli()}
		one := base
		one.ServerID = sid[1]
		scoped := base
		scoped.Scope = []int64{sid[0], sid[2]}
		all := base
		all.Scope = sid
		none := base
		none.Scope = []int64{}
		filters = append(filters, base, one, scoped, all, none)
	}
	filters = append(filters, OverviewFilter{From: now.UnixMilli(), To: now.UnixMilli()})
	truncated, flagged := false, false
	for _, f := range filters {
		// With a server scope the previous query sorted the plays itself and
		// left the order of plays starting at the same instant to SQLite;
		// Overview now orders those newest id first, as the index scan does
		// without a scope. The reference gets the same tie-break there.
		want, werr := overviewReference(ctx, s, f, len(f.Scope) > 0)
		got, gerr := s.Overview(ctx, f)
		if werr != nil || gerr != nil {
			t.Fatalf("%+v: errors %v, %v", f, gerr, werr)
		}
		if !reflect.DeepEqual(got, want) {
			gj, _ := json.MarshalIndent(got, "", " ")
			wj, _ := json.MarshalIndent(want, "", " ")
			gl, wl := strings.Split(string(gj), "\n"), strings.Split(string(wj), "\n")
			for i := range min(len(gl), len(wl)) {
				if gl[i] != wl[i] {
					t.Logf("line %d: got %s want %s", i, gl[i], wl[i])
					break
				}
			}
			t.Fatalf("%+v differs:\n got  %+v\n want %+v", f, got, want)
		}
		truncated = truncated || got.Summary.Truncated
		flagged = flagged || len(got.Flagged) > 0 && len(got.Findings) > 0
	}
	if !truncated || !flagged {
		t.Fatalf("comparison did not cover truncation (%v) or findings (%v)", truncated, flagged)
	}
}

// overviewReference is the previous implementation of Overview: one query
// for the plays, then server availability. tieBreak orders plays starting
// at the same instant by id, newest first.
func overviewReference(ctx context.Context, s *Service, f OverviewFilter, tieBreak bool) (*Overview, error) {
	where := []string{"p.started_at>=?", "p.started_at<?"}
	args := []any{f.From, f.To}
	if f.ServerID > 0 {
		where, args = append(where, "p.server_id=?"), append(args, f.ServerID)
	}
	if f.Scope != nil {
		w, a := inScope("p.server_id", f.Scope)
		where, args = append(where, w), append(args, a...)
	}
	q := `SELECT ` + playCols + `,
		(SELECT group_concat(e.kind) FROM play_events e WHERE e.play_id=p.id AND e.kind IN ('stall_suspected', 'gap', 'method_change')),
		d.speed_samples, d.slow_samples, d.min_speed, d.sum_speed, d.min_lead_ms, d.max_cpu, d.hw_accel, d.slow_first_ts, d.slow_last_ts
		FROM plays p LEFT JOIN servers s ON s.id=p.server_id LEFT JOIN diag_play_samples d ON d.play_id=p.id
		WHERE ` + strings.Join(where, " AND ") + ` ORDER BY p.started_at DESC` + map[bool]string{true: ", p.id DESC"}[tieBreak] + ` LIMIT ?`
	rows, err := s.db.R.QueryContext(ctx, q, append(args, maxOverviewPlays+1)...)
	if err != nil {
		return nil, err
	}
	var list []PlayRow
	for rows.Next() {
		var r PlayRow
		var speedN, slowN sql.NullInt64
		var minSpeed, sum, maxCPU sql.NullFloat64
		var minLead, slowFirst, slowLast sql.NullInt64
		var hw, flags sql.NullString
		p, err := scanPlay(rows, &flags, &speedN, &slowN, &minSpeed, &sum, &minLead, &maxCPU, &hw, &slowFirst, &slowLast)
		if err != nil {
			rows.Close()
			return nil, err
		}
		r.Play = *p
		// One read of the play's flagged events (index play_events_flags)
		// instead of one per kind.
		if flags.Valid {
			for _, k := range strings.Split(flags.String, ",") {
				switch k {
				case "stall_suspected":
					r.Stalls++
				case "gap":
					r.Gaps++
				case "method_change":
					r.MethodChanges++
				}
			}
		}
		if speedN.Valid {
			sm := &Samples{SpeedSamples: int(speedN.Int64), SlowSamples: int(slowN.Int64), HWAccel: hw.String}
			if minSpeed.Valid {
				sm.MinSpeed = &minSpeed.Float64
			}
			if sum.Valid && sm.SpeedSamples > 0 {
				avg := sum.Float64 / float64(sm.SpeedSamples)
				sm.AvgSpeed = &avg
			}
			if minLead.Valid {
				sm.MinLeadMS = &minLead.Int64
			}
			if maxCPU.Valid {
				sm.MaxCPU = &maxCPU.Float64
			}
			if slowFirst.Valid {
				sm.SlowFirstTS = &slowFirst.Int64
			}
			if slowLast.Valid {
				sm.SlowLastTS = &slowLast.Int64
			}
			r.Samples = sm
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ov := &Overview{From: f.From, To: f.To, Findings: []Finding{}, Flagged: []FlaggedPlay{}, Availability: []ServerAvailability{}, ObservedFrom: ObservedFrom}
	if len(list) > maxOverviewPlays {
		list = list[:maxOverviewPlays]
		ov.Summary.Truncated = true
	}
	for i := range list {
		r := &list[i]
		ov.Summary.Plays++
		if isTranscoding(&r.Play) {
			ov.Summary.Converted++
		}
		if r.Stalls > 0 {
			ov.Summary.WithStalls++
		}
		if r.EndReason == "server_offline" {
			ov.Summary.Interrupted++
		}
		if r.Samples != nil && r.Samples.SpeedSamples > 0 {
			ov.Summary.SpeedSampled++
		}
		if slowNotAhead(r.Samples) {
			ov.Summary.SlowTranscodes++
		}
		fs := AnalyzePlay(quickInput(r))
		var codes []string
		for _, f := range fs {
			if f.Code == "incomplete_observation" || f.Code == "method_changed" {
				continue
			}
			codes = append(codes, f.Code)
		}
		if len(codes) > 0 && len(ov.Flagged) < 200 {
			ov.Flagged = append(ov.Flagged, FlaggedPlay{ID: r.ID, ServerID: r.ServerID, ServerName: r.ServerName, StartedAt: r.StartedAt,
				UserName: r.UserName, Title: r.Title, Series: r.SeriesTitle, Client: r.Client, DeviceName: r.DeviceName, Method: r.Method,
				Codes: codes, Severity: WorstSeverity(fs)})
		}
	}
	ov.Availability, err = s.availability(ctx, f)
	if err != nil {
		return nil, err
	}
	ov.Findings = AnalyzeAggregate(list, ov.Availability)
	if ov.Findings == nil {
		ov.Findings = []Finding{}
	}
	return ov, nil
}
