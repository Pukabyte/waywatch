package diagnostics

import (
	"strings"
	"testing"
	"time"
)

func (e *env) tplay(t *testing.T, start time.Time, client, user, reasons, vdec, adec, acodec, vcodec, subCodec string, burn int, mins int) {
	t.Helper()
	_, err := e.db.W.Exec(`INSERT INTO plays(server_id,user_name,title,client,device_name,started_at,stopped_at,last_seen_at,play_method,video_decision,audio_decision,
		transcode_reasons,source_audio_codec,source_video_codec,subtitle_codec,subtitle_burn_in,source_height,watched_ms,state,outcome,end_reason)
		VALUES(?,?,?,?,?,?,?,?,'transcode',?,?,?,?,?,?,?,1080,?,'ended','completed','stopped')`, e.server, user, "T", client, "d",
		start.UnixMilli(), start.Add(time.Duration(mins)*time.Minute).UnixMilli(), start.Add(time.Duration(mins)*time.Minute).UnixMilli(),
		vdec, adec, reasons, acodec, vcodec, subCodec, burn, int64(mins)*60000)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInsightsCausesAndRecommendations(t *testing.T) {
	e := newEnv(t)
	d := e.now.Add(-48 * time.Hour)
	for i := 0; i < 4; i++ { // TrueHD audio, reasons reported
		e.tplay(t, d.Add(time.Duration(i)*time.Hour), "Roku", "u"+string(rune('a'+i%2)), `["AudioCodecNotSupported"]`, "copy", "transcode", "truehd", "h264", "", 0, 60)
	}
	for i := 0; i < 3; i++ { // PGS burn-in, Plex style: no reasons
		e.tplay(t, d.Add(time.Duration(i)*time.Hour), "Plex Web", "ub", `[]`, "transcode", "transcode", "aac", "hevc", "pgs", 1, 120)
	}
	e.tplay(t, d, "Odd", "uc", `[]`, "transcode", "copy", "aac", "h264", "", 0, 30) // too few for advice
	e.play(t, d, "direct_play", "[]", 0)

	in, err := e.s.Insights(e.ctx, InsightsFilter{From: e.now.Add(-7 * 24 * time.Hour).UnixMilli(), To: e.now.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if in.Summary.TranscodePlays != 8 || in.Summary.Plays != 9 || in.Summary.WithoutReasons != 4 {
		t.Fatalf("summary %+v", in.Summary)
	}
	if len(in.Series) == 0 || len(in.Causes) != 3 {
		t.Fatalf("series %d causes %d", len(in.Series), len(in.Causes))
	}
	top := in.Causes[0] // 6 h of burn-in beats 4 h of audio
	if top.Kind != KindSubtitle || top.Plays != 3 || top.Recommendation == nil || top.Recommendation.Code != "subtitle_image" || top.Recommendation.Confidence != Likely {
		t.Fatalf("top %+v rec %+v", top, top.Recommendation)
	}
	var audio, odd *InsightCause
	for i := range in.Causes {
		switch in.Causes[i].Client {
		case "Roku":
			audio = &in.Causes[i]
		case "Odd":
			odd = &in.Causes[i]
		}
	}
	if audio == nil || audio.Users != 2 || audio.Recommendation == nil || audio.Recommendation.Code != "audio_hd_codec" || audio.Recommendation.Confidence != Confirmed {
		t.Fatalf("audio %+v", audio)
	}
	if !strings.Contains(audio.Recommendation.Text, "likely") || len(audio.Reasons) != 1 || !strings.Contains(audio.Reasons[0], "audio codec") {
		t.Fatalf("words: %+v", audio)
	}
	if odd == nil || odd.Recommendation != nil {
		t.Fatalf("a 1-play cause must not get advice: %+v", odd)
	}
	if in.WhatIf == nil || in.WhatIf.CauseID != top.ID || in.WhatIf.HoursAvoided < 5.9 || in.WhatIf.HoursAvoided > 6.1 {
		t.Fatalf("what if %+v", in.WhatIf)
	}
	var share float64
	for _, c := range in.Causes {
		share += c.LoadShare
	}
	if share < 0.999 || share > 1.001 {
		t.Fatalf("load shares sum to %v", share)
	}
	if len(in.Caveats) < 2 || !strings.Contains(in.Caveats[0], "Plex") {
		t.Fatalf("caveats %v", in.Caveats)
	}
	// Scope: a server outside the scope sees nothing.
	none, err := e.s.Insights(e.ctx, InsightsFilter{From: 0, To: e.now.UnixMilli(), Scope: []int64{9999}})
	if err != nil || none.Summary.Plays != 0 || len(none.Causes) != 0 || none.WhatIf != nil {
		t.Fatalf("scoped: %+v %v", none, err)
	}
}

func TestReasonWords(t *testing.T) {
	if got := ReasonWords("AudioCodecNotSupported"); !strings.Contains(got, "audio codec") {
		t.Fatal(got)
	}
	if got := ReasonWords("SomeNewReason_Code"); got != "some new reason code" {
		t.Fatal(got)
	}
}

// The queries must use the partial and covering indexes, not scan plays.
func TestInsightsQueryPlans(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{
		`SELECT started_at/86400000, play_method='transcode', COUNT(*), SUM(watched_ms) FROM plays WHERE started_at>=1 AND started_at<2 AND state='ended' GROUP BY 1, 2`,
		`SELECT id, client FROM plays WHERE play_method='transcode' AND started_at>=1 AND started_at<2 AND state='ended' ORDER BY started_at DESC LIMIT 5`,
	} {
		rows, err := e.db.R.Query(`EXPLAIN QUERY PLAN ` + q)
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for rows.Next() {
			var a, b, c int
			var detail string
			if err := rows.Scan(&a, &b, &c, &detail); err != nil {
				t.Fatal(err)
			}
			plan.WriteString(detail + "\n")
		}
		rows.Close()
		if !strings.Contains(plan.String(), "USING") || strings.Contains(plan.String(), "SCAN plays\n") {
			t.Errorf("full scan for %q:\n%s", q, plan.String())
		}
		t.Log(plan.String())
	}
}
