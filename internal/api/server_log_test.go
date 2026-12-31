package api

import (
	"context"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/privacy"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func (f *fakeProvider) ScheduledTasks(context.Context) ([]providers.ScheduledTask, error) {
	return []providers.ScheduledTask{{ID: "scan", Name: "Scan", State: "idle", Schedule: "Every day"}}, nil
}

func (f *fakeProvider) ActivityLog(_ context.Context, cursor string, _ int) (providers.ActivityLogPage, error) {
	if cursor == "bad" {
		return providers.ActivityLogPage{}, &providers.Error{Kind: providers.ErrUnauthorized, StatusCode: 403}
	}
	return providers.ActivityLogPage{Next: "1", Entries: []providers.ActivityEntry{{ID: "1", Time: time.Unix(1, 0), Severity: "warning",
		Title: "alice failed to sign in from 203.0.113.7.", UserID: "r-alice", Address: "203.0.113.7"}}}, nil
}

func (f *fakeProvider) Devices(context.Context) ([]providers.Device, error) {
	return []providers.Device{
		{ID: "d1", Name: "Old TV", LastUserID: "r-gone", LastUserName: "gone", LastActivity: time.Unix(1, 0)},
		{ID: "d2", Name: "Phone", LastUserID: "r-alice", LastActivity: time.Unix(2, 0)},
	}, nil
}

func TestServerTasksAndActivityLog(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id, other := e.addServer(a, "One"), e.addServer(a, "Two")
	alice := e.mediaUser(id, "alice", false, 0)
	for _, s := range []int64{id, other} { // the workers start in the background
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if _, err := e.tracker.Provider(s); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
	}
	path := func(id int64, what string) string { return "/api/v1/servers/" + itoa(id) + what }

	var tasks struct{ Tasks []providers.ScheduledTask }
	if code := a.do("GET", path(id, "/tasks"), nil, &tasks); code != 200 || len(tasks.Tasks) != 1 || tasks.Tasks[0].Schedule != "Every day" {
		t.Fatalf("tasks: %d %+v", code, tasks)
	}
	var devs struct {
		Total   int
		Devices []serverDevice
	}
	if code := a.do("GET", path(id, "/devices"), nil, &devs); code != 200 || devs.Total != 2 || len(devs.Devices) != 2 {
		t.Fatalf("devices: %d %+v", code, devs)
	}
	if d := devs.Devices; d[0].ID != "d2" || d[0].MediaUserID == nil || *d[0].MediaUserID != alice || d[0].LastUserName != "alice" ||
		d[1].MediaUserID != nil || d[1].LastUserName != "gone" {
		t.Errorf("devices = %+v", d)
	}
	type logOut struct {
		Entries []struct {
			Title, Address string
			MediaUserID    *int64 `json:"media_user_id"`
			UserName       string `json:"user_name"`
		}
		NextCursor string `json:"next_cursor"`
	}
	var log logOut
	if code := a.do("GET", path(id, "/activity-log"), nil, &log); code != 200 || len(log.Entries) != 1 || log.NextCursor != "1" {
		t.Fatalf("log: %d %+v", code, log)
	}
	if got := log.Entries[0]; got.Address != "203.0.113.7" || got.MediaUserID == nil || *got.MediaUserID != alice || got.UserName != "alice" {
		t.Errorf("entry = %+v", got)
	}
	if code := a.do("GET", path(id, "/activity-log?cursor=bad"), nil, nil); code != 502 {
		t.Errorf("refused by the server: %d, want 502", code)
	}

	// Without users.view_ip the address is hidden, also inside the sentence.
	c := e.accountWithPerms(a, "support", []string{"servers.view", "users.view", "diagnostics.run"}, id)
	log = logOut{}
	if code := c.do("GET", path(id, "/activity-log"), nil, &log); code != 200 {
		t.Fatalf("support: %d", code)
	}
	if got := log.Entries[0]; got.Address != "" || got.Title != "alice failed to sign in from (address hidden)." {
		t.Errorf("masked entry = %+v", got)
	}
	if code := c.do("GET", path(other, "/devices"), nil, nil); code != 404 {
		t.Errorf("devices of a server outside the scope: %d, want 404", code)
	}
	if code := c.do("GET", path(other, "/activity-log"), nil, nil); code != 404 {
		t.Errorf("server outside the scope: %d, want 404", code)
	}
	v := e.accountWithPerms(a, "viewer2", []string{"servers.view", "users.view"})
	if code := v.do("GET", path(id, "/activity-log"), nil, nil); code != 403 {
		t.Errorf("without diagnostics.run: %d, want 403", code)
	}
}

func TestMaskAddresses(t *testing.T) {
	hide := func(string) string { return "" }
	for in, want := range map[string]string{
		"IP address: 203.0.113.7":              "IP address: (address hidden)",
		"from [2001:db8::1]:8096, retrying":    "from (address hidden), retrying",
		"from 2001:db8::1 at 12:30:45":         "from (address hidden) at 12:30:45",
		"from 203.0.113.7:51000.":              "from (address hidden).",
		"Scan took 4.5 minutes. Done: 3 of 3.": "Scan took 4.5 minutes. Done: 3 of 3.",
	} {
		if got := maskAddresses(in, hide); got != want {
			t.Errorf("maskAddresses(%q) = %q, want %q", in, got, want)
		}
	}
	if got := maskAddresses("from 203.0.113.7", privacy.Network); got != "from 203.0.113.0/24" {
		t.Errorf("network view = %q", got)
	}
}
