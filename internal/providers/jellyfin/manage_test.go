package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestStopPlayback(t *testing.T) {
	fs := newFakeServer(t)
	fs.noContent("POST /Sessions/5e5510a0000040008000000000000002/Playing/Stop")
	p := newTestProvider(t, fs, testKey)
	if err := p.StopPlayback(context.Background(), "5e5510a0000040008000000000000002"); err != nil {
		t.Fatal(err)
	}
	r := fs.requests("POST", "/Sessions/5e5510a0000040008000000000000002/Playing/Stop")
	if len(r) != 1 || r[0].Body != "" || r[0].Query != "" {
		t.Fatalf("requests = %+v", r)
	}
	if err := p.StopPlayback(context.Background(), "../System/Restart"); err == nil {
		t.Fatal("path-altering session id accepted")
	}
	if err := p.StopPlayback(context.Background(), "missing"); providers.KindOf(err) != providers.ErrNotFound {
		t.Fatalf("unknown session err = %v", err)
	}
}

func TestSendMessage(t *testing.T) {
	fs := newFakeServer(t)
	fs.noContent("POST /Sessions/s1/Message")
	p := newTestProvider(t, fs, testKey)
	ctx := context.Background()

	if err := p.SendMessage(ctx, "s1", "Waywatch", "Server restarts in 5 minutes", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := p.SendMessage(ctx, "s1", "", "No timeout", 0); err != nil {
		t.Fatal(err)
	}
	r := fs.requests("POST", "/Sessions/s1/Message")
	if len(r) != 2 {
		t.Fatalf("requests = %+v", r)
	}
	var b1, b2 map[string]any
	_ = json.Unmarshal([]byte(r[0].Body), &b1)
	_ = json.Unmarshal([]byte(r[1].Body), &b2)
	if !reflect.DeepEqual(b1, map[string]any{"Header": "Waywatch", "Text": "Server restarts in 5 minutes", "TimeoutMs": float64(10000)}) {
		t.Errorf("body 1 = %s", r[0].Body)
	}
	if !reflect.DeepEqual(b2, map[string]any{"Text": "No timeout"}) {
		t.Errorf("body 2 = %s", r[1].Body)
	}
	if err := p.SendMessage(ctx, "s1", "h", "  ", 0); err == nil {
		t.Fatal("empty text accepted")
	}
}

func TestUsers(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /Users", "users.json")
	got, err := newTestProvider(t, fs, testKey).Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d users", len(got))
	}
	want0 := providers.User{ID: "a11ce000000040008000000000000001", Name: "alice", IsAdmin: true,
		LastActivity: time.Date(2026, 12, 14, 20, 31, 5, 441209300, time.UTC),
		LastLogin:    time.Date(2026, 12, 14, 19, 2, 11, 555123400, time.UTC)}
	if !reflect.DeepEqual(got[0], want0) {
		t.Errorf("alice = %+v", got[0])
	}
	if got[1].Name != "bob" || got[1].IsAdmin || got[1].IsDisabled {
		t.Errorf("bob = %+v", got[1])
	}
	if got[2].Name != "carol" || !got[2].IsDisabled {
		t.Errorf("carol = %+v", got[2])
	}
}

// userRoutes serves GET /Users/{id} from the users fixture.
func userRoutes(t *testing.T, fs *fakeServer) map[string]map[string]any {
	var users []map[string]any
	if err := json.Unmarshal([]byte(readFixture(t, "users.json")), &users); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, u := range users {
		id := u["Id"].(string)
		b, _ := json.Marshal(u)
		fs.json("GET /Users/"+id, string(b))
		fs.noContent("POST /Users/" + id + "/Policy")
		byID[id] = u
	}
	return byID
}

func TestSetUserDisabled(t *testing.T) {
	ctx := context.Background()
	const bob, alice, carol = "b0b00000000040008000000000000002", "a11ce000000040008000000000000001", "ca401000000040008000000000000003"

	t.Run("disable flips only IsDisabled", func(t *testing.T) {
		fs := newFakeServer(t)
		users := userRoutes(t, fs)
		if err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, bob, true); err != nil {
			t.Fatal(err)
		}
		r := fs.requests("POST", "/Users/"+bob+"/Policy")
		if len(r) != 1 {
			t.Fatalf("policy posts = %d", len(r))
		}
		var sent map[string]any
		if err := json.Unmarshal([]byte(r[0].Body), &sent); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{}
		for k, v := range users[bob]["Policy"].(map[string]any) {
			want[k] = v
		}
		want["IsDisabled"] = true
		if !reflect.DeepEqual(sent, want) {
			t.Fatalf("policy body changed more than IsDisabled:\n got %v\nwant %v", sent, want)
		}
		if sent["AuthenticationProviderId"] == nil || sent["PasswordResetProviderId"] == nil {
			t.Fatal("required provider ids missing")
		}
	})

	t.Run("enable disabled user", func(t *testing.T) {
		fs := newFakeServer(t)
		userRoutes(t, fs)
		if err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, carol, false); err != nil {
			t.Fatal(err)
		}
		r := fs.requests("POST", "/Users/"+carol+"/Policy")
		if len(r) != 1 || !strings.Contains(r[0].Body, `"IsDisabled":false`) {
			t.Fatalf("requests = %+v", r)
		}
	})

	t.Run("refuses administrators", func(t *testing.T) {
		fs := newFakeServer(t)
		userRoutes(t, fs)
		err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, alice, true)
		if providers.KindOf(err) != providers.ErrUnsupported || !strings.Contains(err.Error(), "administrators cannot be disabled") {
			t.Fatalf("err = %v", err)
		}
		if r := fs.requests("POST", "/Users/"+alice+"/Policy"); len(r) != 0 {
			t.Fatal("policy was posted for an administrator")
		}
	})

	t.Run("no-op when already in state", func(t *testing.T) {
		fs := newFakeServer(t)
		userRoutes(t, fs)
		if err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, bob, false); err != nil {
			t.Fatal(err)
		}
		if r := fs.requests("POST", "/Users/"+bob+"/Policy"); len(r) != 0 {
			t.Fatal("unnecessary policy write")
		}
	})

	t.Run("server rule 403", func(t *testing.T) {
		fs := newFakeServer(t)
		userRoutes(t, fs)
		fs.handle("POST /Users/"+bob+"/Policy", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Cannot disable the last enabled user.", http.StatusForbidden)
		})
		err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, bob, true)
		var pe *providers.Error
		if !errors.As(err, &pe) || pe.Kind != providers.ErrUnsupported || pe.StatusCode != 403 || !strings.Contains(pe.Hint, "last enabled user") {
			t.Fatalf("err = %#v", err)
		}
	})

	t.Run("refuses incomplete policy", func(t *testing.T) {
		fs := newFakeServer(t)
		fs.json("GET /Users/"+bob, `{"Id":"`+bob+`","Policy":{"IsAdministrator":false,"IsDisabled":false}}`)
		fs.noContent("POST /Users/" + bob + "/Policy")
		err := newTestProvider(t, fs, testKey).SetUserDisabled(ctx, bob, true)
		if providers.KindOf(err) != providers.ErrProtocol {
			t.Fatalf("err = %v", err)
		}
		if r := fs.requests("POST", "/Users/"+bob+"/Policy"); len(r) != 0 {
			t.Fatal("incomplete policy posted")
		}
	})
}

func TestDevicesNeverExposeTokens(t *testing.T) {
	const secret = "a9f7d6c5b4a3928170615243f3e2d1c0"
	fs := newFakeServer(t)
	fs.json("GET /Devices", `{"Items":[
		{"Name":"Firefox","CustomName":"Alice laptop","AccessToken":"`+secret+`","Id":"web-device-0001","LastUserName":"alice",
		 "AppName":"Jellyfin Web","AppVersion":"12.4.0","LastUserId":"a11ce000000040008000000000000001",
		 "DateLastActivity":"2026-12-14T20:31:05.4412093Z","Capabilities":{"PlayableMediaTypes":[],"SupportedCommands":[]}},
		{"Name":"Living Room TV","AccessToken":"`+secret+`","Id":"android-tv-device-0002","AppName":"Android TV","AppVersion":"0.19.4"}
	],"TotalRecordCount":2,"StartIndex":0}`)
	got, err := newTestProvider(t, fs, testKey).Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.Device{
		{ID: "web-device-0001", Name: "Alice laptop", Client: "Jellyfin Web", AppVersion: "12.4.0",
			LastUserID: "a11ce000000040008000000000000001", LastUserName: "alice",
			LastActivity: time.Date(2026, 12, 14, 20, 31, 5, 441209300, time.UTC)},
		{ID: "android-tv-device-0002", Name: "Living Room TV", Client: "Android TV", AppVersion: "0.19.4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("devices = %+v", got)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), secret) || strings.Contains(fmt.Sprintf("%+v", got), secret) {
		t.Fatal("access token exposed")
	}
}

func TestLibraries(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", `[
		{"Name":"Movies","Locations":["/media/movies"],"CollectionType":"movies","ItemId":"11b0000000004000800000000000f001"},
		{"Name":"Shows","Locations":["/media/tv"],"CollectionType":"tvshows","ItemId":"11b0000000004000800000000000f002"},
		{"Name":"Mixed","Locations":["/media/mixed"],"ItemId":"11b0000000004000800000000000f003"},
		{"Name":"Home","CollectionType":"homevideos","ItemId":"11b0000000004000800000000000f004"},
		{"Name":"Broken"}
	]`)
	counts := map[string]string{
		"11b0000000004000800000000000f001": `{"Items":[],"TotalRecordCount":412,"StartIndex":0}`,
		"11b0000000004000800000000000f002": `{"Items":[],"TotalRecordCount":5230,"StartIndex":0}`,
		"11b0000000004000800000000000f003": `{"Items":[],"TotalRecordCount":7,"StartIndex":0}`,
	}
	fs.handle("GET /Items", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("recursive") != "true" || q.Get("limit") != "1" || q.Get("enableTotalRecordCount") != "true" {
			t.Errorf("count query = %s", r.URL.RawQuery)
		}
		body, ok := counts[q.Get("parentId")]
		if !ok {
			http.Error(w, "boom", 500) // homevideos count fails -> nil
			return
		}
		_, _ = io.WriteString(w, body)
	})
	got, err := newTestProvider(t, fs, testKey).Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.Library{
		{ID: "11b0000000004000800000000000f001", Name: "Movies", Kind: "movies", ItemCount: ptr(int64(412))},
		{ID: "11b0000000004000800000000000f002", Name: "Shows", Kind: "tvshows", ItemCount: ptr(int64(5230))},
		{ID: "11b0000000004000800000000000f003", Name: "Mixed", Kind: "mixed", ItemCount: ptr(int64(7))},
		{ID: "11b0000000004000800000000000f004", Name: "Home", Kind: "other"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("libraries = %s", dump(got))
	}
	for _, r := range fs.requests("GET", "/Items") {
		q, _ := url.ParseQuery(r.Query)
		if q.Get("parentId") == "11b0000000004000800000000000f002" && q.Get("includeItemTypes") != "Episode" {
			t.Errorf("tvshows should count episodes: %s", r.Query)
		}
	}
}

func TestRecentlyAdded(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Items", `{"Items":[
		{"Name":"The Example Episode","Id":"e9150de0000040008000000000000b05","Type":"Episode","SeriesName":"Example Show",
		 "SeriesId":"5e41e500000040008000000000000b00","SeriesPrimaryImageTag":"c0ffee","IndexNumber":5,"ParentIndexNumber":2,
		 "RunTimeTicks":31800000000,"ProductionYear":2025,"DateCreated":"2026-11-20T02:04:11.0000000Z","ImageTags":{"Primary":"x"}},
		{"Name":"No Art","Id":"0b1ec70000004000800000000000a009","Type":"Movie","DateCreated":"2026-11-19T00:00:00.0000000Z"}
	],"TotalRecordCount":2,"StartIndex":0}`)
	got, err := newTestProvider(t, fs, testKey).RecentlyAdded(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d", len(got))
	}
	ep := got[0]
	if ep.Type != providers.ItemEpisode || ep.SeriesTitle != "Example Show" || *ep.SeasonNumber != 2 || *ep.EpisodeNumber != 5 ||
		ep.DurationMS != 3_180_000 || ep.ImageItemID != "5e41e500000040008000000000000b00" ||
		!ep.AddedAt.Equal(time.Date(2026, 11, 20, 2, 4, 11, 0, time.UTC)) {
		t.Errorf("episode = %+v", ep)
	}
	if got[1].ImageItemID != "" || got[1].Type != providers.ItemMovie {
		t.Errorf("movie = %+v", got[1])
	}
	r := fs.requests("GET", "/Items")
	q, _ := url.ParseQuery(r[0].Query)
	if q.Get("sortBy") != "DateCreated,SortName" || q.Get("sortOrder") != "Descending" || q.Get("limit") != "5" ||
		q.Get("recursive") != "true" || !strings.Contains(q.Get("fields"), "DateCreated") {
		t.Errorf("query = %s", r[0].Query)
	}
}

func TestImage(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	fs := newFakeServer(t)
	fs.handle("GET /Items/5e41e500000040008000000000000b00/Images/Primary", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	fs.handle("GET /Items/5e41e500000040008000000000000b00/Images/Thumb", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>login</html>")
	})
	p := newTestProvider(t, fs, testKey)
	ctx := context.Background()

	rc, ct, err := p.Image(ctx, "5e41e500000040008000000000000b00", "primary", 300)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if ct != "image/png" || string(b) != string(png) {
		t.Fatalf("ct=%s body=%q", ct, b)
	}
	r := fs.requests("GET", "/Items/5e41e500000040008000000000000b00/Images/Primary")
	q, _ := url.ParseQuery(r[0].Query)
	if q.Get("maxWidth") != "300" {
		t.Errorf("query = %s", r[0].Query)
	}

	if _, _, err := p.Image(ctx, "5e41e500000040008000000000000b00", "backdrop", 0); providers.KindOf(err) != providers.ErrNotFound {
		t.Errorf("missing backdrop err = %v", err)
	}
	if r := fs.requests("GET", "/Items/5e41e500000040008000000000000b00/Images/Backdrop"); len(r) != 1 || strings.Contains(r[0].Query, "maxWidth") {
		t.Errorf("backdrop requests = %+v", r)
	}
	if _, _, err := p.Image(ctx, "5e41e500000040008000000000000b00", "thumb", 100); providers.KindOf(err) != providers.ErrProtocol {
		t.Errorf("non-image err = %v", err)
	}
	_, _, _ = p.Image(ctx, "5e41e500000040008000000000000b00", "logo", 100)
	if r := fs.requests("GET", "/Items/5e41e500000040008000000000000b00/Images/Logo"); len(r) != 1 {
		t.Errorf("logo requests = %+v", r)
	}
	if _, _, err := p.Image(ctx, "5e41e500000040008000000000000b00", "disc", 100); providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("unknown kind err = %v", err)
	}
	if _, _, err := p.Image(ctx, "../../System/Info", "primary", 100); err == nil {
		t.Error("path-altering item id accepted")
	}
}

func TestScheduledTasks(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /ScheduledTasks", `[
		{"Name":"Scan Media Library","State":"Running","CurrentProgressPercentage":42.5,"Id":"t1","Category":"Library","IsHidden":false,"Key":"RefreshLibrary","Triggers":[{"Type":"IntervalTrigger","IntervalTicks":432000000000}],
		 "LastExecutionResult":{"StartTimeUtc":"2026-12-13T03:00:00.0000000Z","EndTimeUtc":"2026-12-13T03:04:10.0000000Z","Status":"Failed","ErrorMessage":"no space","Name":"Scan Media Library","Key":"RefreshLibrary","Id":"t1"}},
		{"Name":"Clean Cache","State":"Idle","Id":"t2","Category":"Maintenance","IsHidden":false,"Triggers":[]}
	]`)
	got, err := newTestProvider(t, fs, testKey).ScheduledTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.ScheduledTask{
		{ID: "t1", Name: "Scan Media Library", Category: "Library", State: "running", Progress: ptr(42.5), Schedule: "Every 12 hours", LastStatus: "failed", LastError: "no space",
			LastStarted: time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC), LastEnded: time.Date(2026, 12, 13, 3, 4, 10, 0, time.UTC)},
		{ID: "t2", Name: "Clean Cache", Category: "Maintenance", State: "idle", Schedule: "Only when started by hand"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tasks = %s", dump(got))
	}
	if r := fs.requests("GET", "/ScheduledTasks"); r[0].Query != "isHidden=false" {
		t.Errorf("query = %s", r[0].Query)
	}
}

func TestActivityLog(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /System/ActivityLog/Entries", readFixture(t, "activity_log_entries.json"))
	page, err := newTestProvider(t, fs, testKey).ActivityLog(context.Background(), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 4 || page.Next != "" {
		t.Fatalf("page = %+v", page)
	}
	want := providers.ActivityEntry{ID: "4812", Time: time.Date(2026, 12, 14, 21, 2, 40, 118_000_000, time.UTC), Severity: "info",
		Type: "VideoPlaybackStopped", Title: "alice has finished playing Example Movie on Firefox", UserID: "a11ce000000040008000000000000001"}
	if page.Entries[0] != want {
		t.Errorf("entry = %+v", page.Entries[0])
	}
	if r := fs.requests("GET", "/System/ActivityLog/Entries"); r[0].Query != "limit=50&startIndex=0" {
		t.Errorf("query = %s", r[0].Query)
	}
}
