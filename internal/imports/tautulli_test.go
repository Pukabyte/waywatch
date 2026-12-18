package imports

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestTautulliHistory(t *testing.T) {
	p := parseWith(t, KindTautulli, readFile(t, "tautulli_history.synthesized.json"), Options{}, nil)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 4 || len(p.errs) != 1 {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	if !strings.Contains(p.errs[0].Message, "started") {
		t.Errorf("row error = %+v", p.errs[0])
	}
	notes := strings.Join(p.notes, " ")
	if !strings.Contains(notes, "grouped") || !strings.Contains(notes, "in progress") {
		t.Errorf("notes = %v", p.notes)
	}

	ep := byKey(t, p.plays, "tautulli:1124")
	if ep.Source != "tautulli" || ep.ServerKey != tautulliServerKey || ep.UserID != "8008135" || ep.UserName != "viewer-one" {
		t.Errorf("episode ids = %+v", ep)
	}
	if !ep.StartedAt.Equal(time.Unix(1765797300, 0)) || !ep.StoppedAt.Equal(time.Unix(1765800000, 0)) || ep.StartApprox || ep.WatchedMS != 2_580_000 ||
		ep.PausedMS == nil || *ep.PausedMS != 120_000 {
		t.Errorf("episode times = %+v", ep)
	}
	if ep.Method != providers.MethodTranscode || ep.Client != "Plex for Android (Mobile)" || ep.DeviceName != "Pixel" || ep.DeviceID != "client-phone" || ep.RemoteAddress != "198.51.100.20" {
		t.Errorf("episode client = %+v", ep)
	}
	it := ep.Item
	if it.ID != "4001" || it.Type != providers.ItemEpisode || it.Title != "The Long Night" || it.SeriesTitle != "Harbour Lights" ||
		it.SeasonNumber == nil || *it.SeasonNumber != 2 || it.EpisodeNumber == nil || *it.EpisodeNumber != 3 || it.LibraryID != "2" || it.Year == nil || *it.Year != 2025 {
		t.Errorf("episode item = %+v", it)
	}
	if ep.Completed == nil || !*ep.Completed || ep.CompletionPct == nil || *ep.CompletionPct != 97 || ep.Extra["tautulli_location"] != "wan" {
		t.Errorf("episode verdict = %+v", ep)
	}

	mv := byKey(t, p.plays, "tautulli:1101")
	if mv.Method != providers.MethodDirectPlay || mv.Item.Type != providers.ItemMovie || mv.Item.SeasonNumber != nil || mv.Completed == nil || *mv.Completed ||
		mv.Extra["tautulli_group_count"] != "2" || mv.UserID != "1000001" {
		t.Errorf("movie = %+v", mv)
	}
	tr := byKey(t, p.plays, "tautulli:1090")
	if tr.Method != providers.MethodDirectStream || tr.Item.Type != providers.ItemTrack || tr.Item.SeriesTitle != "The Gulls" || tr.UserID != "8008135" {
		t.Errorf("track = %+v", tr)
	}
	lv := byKey(t, p.plays, "tautulli:1080")
	if lv.Item.Type != providers.ItemLiveTV || lv.CompletionPct != nil {
		t.Errorf("live = %+v", lv)
	}
	for _, h := range p.plays {
		hh := h
		if err := validate(&hh, time.Unix(1766000000, 0)); err != nil {
			t.Errorf("%s fails validation: %v", h.Key, err)
		}
	}
}

func TestTautulliAcceptsInnerLevels(t *testing.T) {
	row := `{"row_id":5,"started":1765000000,"stopped":1765000600,"play_duration":600,"media_type":"movie","title":"M","rating_key":1,"user_id":2,"user":"u"}`
	for name, doc := range map[string]string{
		"array":        `[` + row + `]`,
		"datatables":   `{"recordsTotal":1,"data":[` + row + `]}`,
		"full":         `{"response":{"result":"success","message":null,"data":{"recordsTotal":1,"data":[` + row + `]}}}`,
		"bom":          "\xef\xbb\xbf[" + row + `]`,
		"extra fields": `{"response":{"data":{"total_duration":"x","nested":{"data":[1,2]},"data":[` + row + `]},"result":"success"}}`,
	} {
		p := parseWith(t, KindTautulli, []byte(doc), Options{}, nil)
		if p.result != nil || len(p.plays) != 1 || p.plays[0].Key != "tautulli:5" {
			t.Errorf("%s: err=%v plays=%d", name, p.result, len(p.plays))
		}
	}
}

func TestTautulliRejectsOtherFiles(t *testing.T) {
	for name, doc := range map[string]string{
		"empty":     ``,
		"csv":       `a,b,c`,
		"no rows":   `{"response":{"result":"error","message":"Invalid apikey","data":{}}}`,
		"jellystat": `{"type":"table","table":"jf_playback_activity"}`,
	} {
		if p := parseWith(t, KindTautulli, []byte(doc), Options{}, nil); p.result == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Older Tautulli versions name the played time "duration".
	p := parseWith(t, KindTautulli, []byte(`[{"id":9,"started":1765000000,"duration":300,"media_type":"movie","title":"Old"}]`), Options{}, nil)
	if p.result != nil || len(p.plays) != 1 || p.plays[0].WatchedMS != 300_000 || p.plays[0].Key != "tautulli:9" {
		t.Fatalf("legacy duration: %+v %v", p.plays, p.result)
	}
}

// TestTautulliLiveEmptyHistory reads the documented get_history command's
// answer as returned by Tautulli 2.19.2 with no recorded plays: an empty file
// is a valid import of nothing, not an error.
func TestTautulliLiveEmptyHistory(t *testing.T) {
	p := parseWith(t, KindTautulli, readFile(t, "tautulli_history_empty.live.json"), Options{}, nil)
	if p.result != nil || len(p.plays) != 0 || len(p.errs) != 0 || len(p.notes) != 0 {
		t.Fatalf("err=%v plays=%d errs=%v notes=%v", p.result, len(p.plays), p.errs, p.notes)
	}
}
