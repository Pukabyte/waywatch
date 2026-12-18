package api

import (
	"testing"
	"time"
)

// seedLibrary stores a completed library sync with one movie on a server.
func (e *env) seedLibrary(server int64, remote, title string, size int64) {
	e.t.Helper()
	now := time.Now().UnixMilli()
	if _, err := e.db.W.Exec(`INSERT INTO library_items(server_id,remote_id,library_remote_id,item_type,title,year,added_at,size_bytes,
		resolution,video_codec,imdb_id,meta_hash,first_seen_at,last_seen_at,seen_gen) VALUES(?,?,'lib','movie',?,2020,?,?,'1080p','h264','',
		'h',?,?,1)`, server, remote, title, now-86400000*60, size, now, now); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO library_sync(server_id,generation,last_complete_at,complete_passes,baseline_at) VALUES(?,1,?,1,?)
		ON CONFLICT(server_id) DO NOTHING`, server, now, now); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO library_item_events(server_id,item_id,ts,kind,library_remote_id,item_type,title)
		SELECT server_id,id,?,'added','lib','movie',title FROM library_items WHERE server_id=? AND remote_id=?`, now, server, remote); err != nil {
		e.t.Fatal(err)
	}
}

func TestLibraryRoutesRespectScopeAndPermissions(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	other := e.addServer(a, "Other")
	e.seedLibrary(mine, "m1", "Mine Movie", 100)
	e.seedLibrary(other, "o1", "Other Movie", 200)

	var items struct {
		Items []struct {
			Title    string `json:"title"`
			ServerID int64  `json:"server_id"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if code := a.do("GET", "/api/v1/library/items", nil, &items); code != 200 || items.Total != 2 {
		t.Fatalf("admin items: %d %+v", code, items)
	}
	scoped := e.account(a, "scopedlib", "admin", []int64{mine})
	for _, path := range []string{"/api/v1/library/items", "/api/v1/library/items?server_id=" + itoa(other)} {
		items.Items, items.Total = nil, 0
		if code := scoped.do("GET", path, nil, &items); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		for _, it := range items.Items {
			if it.ServerID != mine {
				t.Fatalf("%s leaked %+v", path, it)
			}
		}
	}
	var status struct {
		Servers []struct {
			ServerID  int64 `json:"server_id"`
			Supported bool  `json:"supported"`
			Items     int64 `json:"items"`
		} `json:"servers"`
	}
	scoped.do("GET", "/api/v1/library/status", nil, &status)
	if len(status.Servers) != 1 || status.Servers[0].ServerID != mine || status.Servers[0].Items != 1 {
		t.Fatalf("scoped status: %+v", status)
	}
	var overview struct {
		Items     int64 `json:"items"`
		SizeBytes int64 `json:"size_bytes"`
	}
	scoped.do("GET", "/api/v1/library/overview", nil, &overview)
	if overview.Items != 1 || overview.SizeBytes != 100 {
		t.Fatalf("scoped overview: %+v", overview)
	}
	var changes []struct {
		Title string `json:"title"`
	}
	scoped.do("GET", "/api/v1/library/changes", nil, &changes)
	if len(changes) != 1 || changes[0].Title != "Mine Movie" {
		t.Fatalf("scoped changes: %+v", changes)
	}
	var never struct {
		Total int64 `json:"total"`
	}
	scoped.do("GET", "/api/v1/library/watch?kind=never&min_age_days=1", nil, &never)
	if never.Total != 1 {
		t.Fatalf("scoped never watched: %+v", never)
	}
	// Sync settings: the caller's own servers only.
	if code := scoped.do("PATCH", "/api/v1/library/sync/"+itoa(other), map[string]any{"enabled": false}, nil); code != 404 {
		t.Fatalf("patch other server: %d", code)
	}
	if code := scoped.do("POST", "/api/v1/library/sync/"+itoa(other)+"/run", nil, nil); code != 404 {
		t.Fatalf("run other server: %d", code)
	}
	var st struct {
		Sync struct {
			Enabled bool `json:"enabled"`
		} `json:"sync"`
	}
	if code := scoped.do("PATCH", "/api/v1/library/sync/"+itoa(mine), map[string]any{"enabled": false}, &st); code != 200 || st.Sync.Enabled {
		t.Fatalf("patch own server: %d %+v", code, st)
	}
	if code := scoped.do("PATCH", "/api/v1/library/sync/"+itoa(mine), map[string]any{}, nil); code != 400 {
		t.Fatalf("patch without enabled: %d", code)
	}
	// The test provider cannot list items: running a sync is refused with the reason.
	if code := a.do("POST", "/api/v1/library/sync/"+itoa(mine)+"/run", nil, nil); code != 409 {
		t.Fatalf("run unsupported: %d", code)
	}

	// libraries.view alone: tracked items yes, play-derived analytics no,
	// sync settings no.
	viewer := e.accountWithPerms(a, "libviewer", []string{"libraries.view"})
	if code := viewer.do("GET", "/api/v1/library/overview", nil, nil); code != 200 {
		t.Fatalf("viewer overview: %d", code)
	}
	for _, path := range []string{"/api/v1/library/watch?kind=most", "/api/v1/library/popular?kind=genre", "/api/v1/library/transcoding", "/api/v1/library/recommendations"} {
		if code := viewer.do("GET", path, nil, nil); code != 403 {
			t.Errorf("viewer %s: %d, want 403", path, code)
		}
	}
	if code := viewer.do("PATCH", "/api/v1/library/sync/"+itoa(mine), map[string]any{"enabled": true}, nil); code != 403 {
		t.Fatalf("viewer patch: %d", code)
	}
	if code := a.do("GET", "/api/v1/library/watch?kind=sometimes", nil, nil); code != 400 {
		t.Fatalf("bad kind: %d", code)
	}
	if code := a.do("GET", "/api/v1/library/items?sort=nope", nil, nil); code != 400 {
		t.Fatalf("bad sort: %d", code)
	}
}
