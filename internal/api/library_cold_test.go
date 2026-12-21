package api

import (
	"strings"
	"testing"
)

func TestLibraryColdContentScopeAndPermissions(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	other := e.addServer(a, "Other")
	e.seedLibrary(mine, "m1", "Mine Movie", 100)
	e.seedLibrary(other, "o1", "=Other Movie", 200) // formula-looking title
	scoped := e.account(a, "coldscoped", "admin", []int64{mine})

	var cold struct {
		Total       int64 `json:"total"`
		SizeBytes   int64 `json:"size_bytes"`
		WithoutSize int64 `json:"without_size"`
		Items       []struct {
			ServerID int64 `json:"server_id"`
		} `json:"items"`
	}
	if code := a.do("GET", "/api/v1/library/cold?days=30", nil, &cold); code != 200 || cold.Total != 2 || cold.SizeBytes != 300 {
		t.Fatalf("admin cold: %d %+v", code, cold)
	}
	// Added 60 days ago: not cold for 90 days.
	if code := a.do("GET", "/api/v1/library/cold?days=90", nil, &cold); code != 200 || cold.Total != 0 {
		t.Fatalf("90 days: %d %+v", code, cold)
	}
	for _, path := range []string{"/api/v1/library/cold?days=30", "/api/v1/library/cold?days=30&server_id=" + itoa(other)} {
		if code := scoped.do("GET", path, nil, &cold); code != 200 || cold.Total > 1 {
			t.Fatalf("%s: %d %+v", path, code, cold)
		}
		for _, it := range cold.Items {
			if it.ServerID != mine {
				t.Fatalf("%s leaked %+v", path, it)
			}
		}
	}
	code, body := scoped.raw("/api/v1/library/cold/export?days=30")
	if code != 200 || !strings.Contains(body, "Mine Movie") || strings.Contains(body, "Other Movie") ||
		!strings.HasPrefix(body, "server,library,type,title") {
		t.Fatalf("scoped export: %d %q", code, body)
	}
	if _, body := a.raw("/api/v1/library/cold/export?days=30"); !strings.Contains(body, "'=Other Movie") {
		t.Fatalf("formula not neutralized: %q", body)
	}
	var stats struct {
		Libraries []struct {
			ServerID int64 `json:"server_id"`
			Items    int64 `json:"items"`
		} `json:"libraries"`
	}
	if code := scoped.do("GET", "/api/v1/library/stats?days=30", nil, &stats); code != 200 || len(stats.Libraries) != 1 || stats.Libraries[0].ServerID != mine {
		t.Fatalf("scoped stats: %d %+v", code, stats)
	}
	viewer := e.accountWithPerms(a, "coldviewer", []string{"libraries.view"})
	for _, path := range []string{"/api/v1/library/cold", "/api/v1/library/cold/export", "/api/v1/library/stats"} {
		if code, _ := viewer.raw(path); code != 403 {
			t.Errorf("viewer %s: %d, want 403", path, code)
		}
	}
	if code := a.do("GET", "/api/v1/library/cold?type=series", nil, nil); code != 400 {
		t.Fatalf("bad type: %d", code)
	}
}
