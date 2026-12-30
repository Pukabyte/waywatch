package plex

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestDetectCapabilitiesOwner(t *testing.T) {
	_, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	caps, err := p.DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []providers.Capability{providers.CapSessions, providers.CapTranscodeDetails, providers.CapHWAccelInfo, providers.CapTranscodeSpeed,
		providers.CapRemoteAddress, providers.CapStopPlayback, providers.CapRealtimeEvents, providers.CapLibraries, providers.CapLibraryCounts,
		providers.CapRecentlyAdded, providers.CapImages, providers.CapHistoryImport, providers.CapLibraryItems, providers.CapScheduledTasks} {
		if !caps.Has(c) {
			t.Errorf("%s = %+v, want available", c, caps[c])
		}
	}
	for _, c := range []providers.Capability{providers.CapSendMessage, providers.CapUsers, providers.CapUserManagement, providers.CapDevices,
		providers.CapActivityLog, providers.CapClientBuffering} {
		if caps[c].Support != providers.SupportUnavailable || caps[c].Note == "" {
			t.Errorf("%s = %+v, want unavailable with a reason", c, caps[c])
		}
	}
	if len(caps) != len(providers.AllCapabilities) {
		t.Errorf("caps not normalized: %d", len(caps))
	}
	// Effective keeps every native capability: Plex implements each interface.
	eff := providers.Effective(p, caps)
	if !eff.Has(providers.CapImages) || !eff.Has(providers.CapHistoryImport) || !eff.Has(providers.CapLibraryItems) || !eff.Has(providers.CapScheduledTasks) || eff.Has(providers.CapSendMessage) {
		t.Errorf("effective = %+v", eff)
	}
}

func TestDetectCapabilitiesSharedUserToken(t *testing.T) {
	f, srv := newFakePlex(t)
	f.forbidden["/status/sessions"] = true
	f.forbidden["/status/sessions/history/all"] = true
	caps, err := newTestProvider(t, srv, testToken).DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []providers.Capability{providers.CapSessions, providers.CapStopPlayback, providers.CapRealtimeEvents, providers.CapHistoryImport, providers.CapTranscodeDetails} {
		if caps[c].Support != providers.SupportUnavailable || !strings.Contains(caps[c].Note, "owner") {
			t.Errorf("%s = %+v", c, caps[c])
		}
	}
	if !caps.Has(providers.CapLibraries) {
		t.Error("libraries should still be available")
	}
}

func TestDetectCapabilitiesNoPlexPass(t *testing.T) {
	f, srv := newFakePlex(t)
	f.json("/", []byte(`{"MediaContainer":{"friendlyName":"P","machineIdentifier":"m","version":"1.43.0","myPlexSubscription":"0","eventStream":false}}`))
	caps, err := newTestProvider(t, srv, testToken).DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if caps.Has(providers.CapStopPlayback) || !strings.Contains(caps[providers.CapStopPlayback].Note, "Plex Pass") {
		t.Errorf("stop = %+v", caps[providers.CapStopPlayback])
	}
	if caps.Has(providers.CapRealtimeEvents) {
		t.Errorf("realtime = %+v", caps[providers.CapRealtimeEvents])
	}
}

func TestDetectCapabilitiesBadToken(t *testing.T) {
	_, srv := newFakePlex(t)
	_, err := newTestProvider(t, srv, "nope").DetectCapabilities(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
}

func TestStopPlayback(t *testing.T) {
	f, srv := newFakePlex(t)
	var got http.Request
	f.routes["/status/sessions/terminate"] = func(w http.ResponseWriter, r *http.Request) {
		got = *r
		switch r.URL.Query().Get("sessionId") {
		case "sess-1":
			w.WriteHeader(http.StatusOK)
		case "gone":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}
	p := newTestProvider(t, srv, testToken)
	if err := p.StopPlayback(context.Background(), "sess-1"); err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodPost || got.URL.Query().Get("reason") == "" {
		t.Errorf("request = %s %s", got.Method, got.URL)
	}
	if err := p.StopPlayback(context.Background(), "gone"); providers.KindOf(err) != providers.ErrNotFound {
		t.Errorf("gone: %v", err)
	}
	err := p.StopPlayback(context.Background(), "nopass")
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("feature disabled: %v", err)
	}
	assertNoToken(t, err)
	if err := p.StopPlayback(context.Background(), " "); err == nil {
		t.Error("empty id accepted")
	}
	if err := p.SendMessage(context.Background(), "sess-1", "h", "t", time.Second); providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("message: %v", err)
	}
}

func TestLibraries(t *testing.T) {
	f, srv := newFakePlex(t)
	totals := map[string]string{"1": "120", "2": "3400", "3": "9001"}
	for id, n := range totals {
		n := n
		f.routes["/library/sections/"+id+"/all"] = func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("X-Plex-Container-Size") != "0" || q.Get("type") == "" {
				t.Errorf("count query = %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"MediaContainer":{"size":0,"totalSize":` + n + `,"offset":0}}`))
		}
	}
	libs, err := newTestProvider(t, srv, testToken).Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 4 {
		t.Fatalf("libs = %+v", libs)
	}
	want := []struct {
		id, kind string
		count    int64
	}{{"1", "movies", 120}, {"2", "tvshows", 3400}, {"3", "music", 9001}, {"4", "other", -1}}
	for i, w := range want {
		l := libs[i]
		if l.ID != w.id || l.Kind != w.kind {
			t.Errorf("lib %d = %+v", i, l)
		}
		if w.count < 0 {
			if l.ItemCount != nil {
				t.Errorf("lib %s: failed count should be nil", l.ID)
			}
		} else if l.ItemCount == nil || *l.ItemCount != w.count {
			t.Errorf("lib %s count = %v", l.ID, l.ItemCount)
		}
	}
}

func TestRecentlyAdded(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes["/library/all"] = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("sort") != "addedAt:desc" || q.Get("limit") != "2" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		switch q.Get("type") {
		case "1":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"10","type":"movie","title":"New Movie","addedAt":1765900000,"thumb":"/library/metadata/10/thumb/1"},{"ratingKey":"11","type":"movie","title":"Old Movie","addedAt":1700000000}]}}`))
		case "4":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"20","type":"episode","title":"Pilot","grandparentTitle":"Show","grandparentRatingKey":"19","index":1,"parentIndex":1,"addedAt":"1765950000"}]}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
	items, err := newTestProvider(t, srv, testToken).RecentlyAdded(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "20" || items[1].ID != "10" {
		t.Fatalf("items = %+v", items)
	}
	if items[0].SeriesTitle != "Show" || items[0].ImageItemID != "19" || !items[0].AddedAt.Equal(time.Unix(1765950000, 0)) {
		t.Errorf("episode = %+v", items[0])
	}
}

// A title's logo is listed in the item's Image array and stays transparent.
func TestLogoImage(t *testing.T) {
	f, srv := newFakePlex(t)
	f.json("/library/metadata/60", []byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"60","thumb":"/library/metadata/60/thumb/1","Image":[
		{"type":"coverPoster","url":"/library/metadata/60/thumb/1"},{"type":"clearLogo","url":"/library/metadata/60/clearLogo/2"}]}]}}`))
	f.json("/library/metadata/61", []byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"61","Image":[{"type":"clearLogo","url":"https://images.example.invalid/x.png"}]}]}}`))
	f.json("/library/metadata/62", []byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"62","thumb":"/library/metadata/62/thumb/1","Image":"unexpected"}]}}`))
	var asked []string
	f.routes["/photo/:/transcode"] = func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("url")+" "+r.URL.Query().Get("format"))
		w.Header().Set("Content-Type", "image/png")
	}
	p := newTestProvider(t, srv, testToken)
	for _, c := range []struct {
		id, kind string
		want     providers.ErrorKind
	}{{"60", "logo", ""}, {"61", "logo", providers.ErrNotFound}, {"62", "logo", providers.ErrNotFound}, {"62", "primary", ""}} {
		rc, _, err := p.Image(context.Background(), c.id, c.kind, 400)
		if err == nil {
			rc.Close()
		}
		if (err == nil) != (c.want == "") || err != nil && providers.KindOf(err) != c.want {
			t.Errorf("%s %s: %v", c.id, c.kind, err)
		}
	}
	if len(asked) != 2 || asked[0] != "/library/metadata/60/clearLogo/2 png" || asked[1] != "/library/metadata/62/thumb/1 " {
		t.Errorf("asked %q", asked)
	}
}

func TestImage(t *testing.T) {
	f, srv := newFakePlex(t)
	var transcodeURL string
	f.routes["/photo/:/transcode"] = func(w http.ResponseWriter, r *http.Request) {
		transcodeURL = r.URL.Query().Get("url")
		if r.URL.Query().Get("width") != "300" {
			t.Errorf("width = %s", r.URL.Query().Get("width"))
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("scaled"))
	}
	f.routes["/library/metadata/4001/thumb/1765000000"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("original"))
	}
	p := newTestProvider(t, srv, testToken)
	rc, ct, err := p.Image(context.Background(), "4001", "primary", 300)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "scaled" || ct != "image/jpeg" || transcodeURL != "/library/metadata/4001/thumb/1765000000" {
		t.Errorf("got %q %q url=%q", b, ct, transcodeURL)
	}
	if strings.Contains(transcodeURL, testToken) {
		t.Error("token embedded in the transcoder URL")
	}

	// The transcoder refuses: fall back to the element itself.
	f.routes["/photo/:/transcode"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }
	rc, _, err = p.Image(context.Background(), "4001", "thumb", 300)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(rc)
	rc.Close()
	if string(b) != "original" {
		t.Errorf("fallback body = %q", b)
	}

	// External artwork is not proxied.
	f.json("/library/metadata/55", []byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"55","thumb":"https://images.example.invalid/x.jpg"}]}}`))
	if _, _, err := p.Image(context.Background(), "55", "primary", 0); providers.KindOf(err) != providers.ErrNotFound {
		t.Errorf("external: %v", err)
	}
	if _, _, err := p.Image(context.Background(), "4001", "disc", 0); providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("kind: %v", err)
	}
	if _, _, err := p.Image(context.Background(), "../x", "primary", 0); err == nil {
		t.Error("path id accepted")
	}
	// Non-image answers are rejected.
	f.routes["/library/metadata/4001/thumb/1765000000"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>"))
	}
	if _, _, err := p.Image(context.Background(), "4001", "primary", 0); providers.KindOf(err) != providers.ErrProtocol {
		t.Errorf("html: %v", err)
	}
}

func TestScheduledTasks(t *testing.T) {
	f, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	tasks, err := p.ScheduledTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 3 {
		t.Fatalf("tasks = %+v", tasks)
	}
	if now := tasks[0]; now.State != "running" || now.Name != "Scanning Movies" || now.Progress == nil || *now.Progress != 37 {
		t.Errorf("activity = %+v", now)
	}
	if b := tasks[1]; b.Name != "Backup Database" || b.Schedule != "Every 3 days" || b.State != "" || !b.LastEnded.IsZero() {
		t.Errorf("backup = %+v", b)
	}
	if tasks[2].Schedule != "Turned off" {
		t.Errorf("disabled = %+v", tasks[2])
	}
	f.forbidden["/butler"] = true
	if _, err := p.ScheduledTasks(context.Background()); providers.KindOf(err) != providers.ErrUnauthorized {
		t.Errorf("shared user token: %v", err)
	}
}
