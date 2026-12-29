package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// fakeUserManager records enable/disable calls made to the fake provider.
var fakeUserManager struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeProvider) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	fakeUserManager.mu.Lock()
	defer fakeUserManager.mu.Unlock()
	if fakeUserManager.err != nil {
		return fakeUserManager.err
	}
	state := "enable"
	if disabled {
		state = "disable"
	}
	fakeUserManager.calls = append(fakeUserManager.calls, state+":"+userID)
	return nil
}

func resetFakeUserManager() []string {
	fakeUserManager.mu.Lock()
	defer fakeUserManager.mu.Unlock()
	c := fakeUserManager.calls
	fakeUserManager.calls, fakeUserManager.err = nil, nil
	return c
}

func (e *env) mediaUser(serverID int64, name string, admin bool, plays int) int64 {
	e.t.Helper()
	res, err := e.db.W.Exec(`INSERT INTO media_users(server_id,remote_id,name,is_admin,first_seen_at,last_seen_at) VALUES(?,?,?,?,1,1)`,
		serverID, "r-"+name, name, admin)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for i := 0; i < plays; i++ {
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,user_name,started_at,last_seen_at,watched_ms,state) VALUES(?,?,?,?,?,?,'ended')`,
			serverID, id, name, 1000+i, 2000+i, 60_000); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

type personOut struct {
	ID       int64
	Name     string
	Plays    int64
	Accounts []struct {
		ID       int64
		ServerID int64 `json:"server_id"`
	}
}

func auditCount(e *env, action string) int {
	var n int
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, action).Scan(&n)
	return n
}

func TestPeopleLinkingAndScope(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1, s2 := e.addServer(a, "One"), e.addServer(a, "Two")
	u1 := e.mediaUser(s1, "alice", false, 2)
	u2 := e.mediaUser(s2, "Alice", false, 3)
	u3 := e.mediaUser(s2, "bob", false, 0)

	// Suggestions only: nothing is linked until an administrator confirms.
	var sug struct {
		Items []struct {
			Reason   string
			Accounts []struct{ ID int64 }
		}
	}
	if code := a.do("GET", "/api/v1/people/suggestions", nil, &sug); code != 200 || len(sug.Items) != 1 || len(sug.Items[0].Accounts) != 2 {
		t.Fatalf("suggestions: %d %+v", code, sug)
	}
	var linked int
	e.db.R.QueryRow(`SELECT COUNT(*) FROM media_users WHERE person_id IS NOT NULL`).Scan(&linked)
	if linked != 0 {
		t.Fatal("suggestions linked accounts")
	}

	var p personOut
	if code := a.do("POST", "/api/v1/people", map[string]any{"name": "Alice", "user_ids": []int64{u1, u2}}, &p); code != 201 || len(p.Accounts) != 2 || p.Plays != 5 {
		t.Fatalf("create: %d %+v", code, p)
	}
	if auditCount(e, "person.created") != 1 || auditCount(e, "person.linked") != 2 {
		t.Fatal("create and links not audited")
	}
	pid := itoa(p.ID)

	// Already linked elsewhere: refused with 409.
	var other personOut
	a.do("POST", "/api/v1/people", map[string]any{"name": "Other"}, &other)
	if code := a.do("POST", "/api/v1/people/"+itoa(other.ID)+"/accounts", map[string]any{"user_id": u1}, nil); code != 409 {
		t.Fatalf("relink: %d", code)
	}

	// The user page shows the person with combined totals.
	var prof struct {
		User struct {
			PersonName *string `json:"person_name"`
		}
		Person *personOut
	}
	a.do("GET", "/api/v1/users/"+itoa(u1), nil, &prof)
	if prof.Person == nil || prof.Person.Plays != 5 || prof.User.PersonName == nil || *prof.User.PersonName != "Alice" {
		t.Fatalf("profile person = %+v", prof)
	}

	// History and the users list filter by person.
	var hist struct{ Total int64 }
	a.do("GET", "/api/v1/history?person_id="+pid, nil, &hist)
	if hist.Total != 5 {
		t.Fatalf("history by person = %d", hist.Total)
	}
	var ul struct{ Total int64 }
	a.do("GET", "/api/v1/users?person_id="+pid, nil, &ul)
	if ul.Total != 2 {
		t.Fatalf("users by person = %d", ul.Total)
	}
	a.do("GET", "/api/v1/users?linked=0", nil, &ul)
	if ul.Total != 1 {
		t.Fatalf("unlinked users = %d", ul.Total)
	}

	// A scoped account sees only the account on its server, and cannot tell
	// that the person has another one.
	scoped := e.account(a, "scopedpeople", "admin", []int64{s1})
	var sp personOut
	if code := scoped.do("GET", "/api/v1/people/"+pid, nil, &sp); code != 200 || len(sp.Accounts) != 1 || sp.Accounts[0].ServerID != s1 || sp.Plays != 2 {
		t.Fatalf("scoped person: %d %+v", code, sp)
	}
	var list struct{ Items []personOut }
	scoped.do("GET", "/api/v1/people", nil, &list)
	if len(list.Items) != 1 || len(list.Items[0].Accounts) != 1 {
		t.Fatalf("scoped list: %+v", list.Items)
	}
	var page struct {
		Total int
		Items []personOut
	}
	if code := scoped.do("GET", "/api/v1/people?q=alcie&limit=5", nil, &page); code != 200 || page.Total != 1 || len(page.Items) != 1 || len(page.Items[0].Accounts) != 1 {
		t.Fatalf("scoped search: %d %+v", code, page)
	}
	if code := a.do("GET", "/api/v1/people?limit=1&offset=1", nil, &page); code != 200 || page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != other.ID {
		t.Fatalf("second page: %d %+v", code, page)
	}
	var closest struct{ Items []struct{ Name string } }
	if code := a.do("GET", "/api/v1/users?sort=match&q=alice", nil, &closest); code != 200 || len(closest.Items) != 2 {
		t.Fatalf("closest users: %d %+v", code, closest)
	}
	scoped.do("GET", "/api/v1/users/"+itoa(u1), nil, &prof)
	if prof.Person == nil || prof.Person.Plays != 2 || len(prof.Person.Accounts) != 1 {
		t.Fatalf("scoped profile person: %+v", prof.Person)
	}
	scoped.do("GET", "/api/v1/history?person_id="+pid, nil, &hist)
	if hist.Total != 2 {
		t.Fatalf("scoped history by person = %d", hist.Total)
	}
	if code := scoped.do("GET", "/api/v1/people/"+itoa(other.ID), nil, nil); code != 404 {
		t.Fatalf("scoped read of a person with no visible account: %d", code)
	}
	// Scoped accounts cannot change people, even with users.manage.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/v1/people", map[string]any{"name": "x"}},
		{"GET", "/api/v1/people/suggestions", nil},
		{"PATCH", "/api/v1/people/" + pid, map[string]any{"name": "x"}},
		{"DELETE", "/api/v1/people/" + pid, nil},
		{"POST", "/api/v1/people/" + pid + "/accounts", map[string]any{"user_id": u3}},
		{"DELETE", "/api/v1/people/" + pid + "/accounts/" + itoa(u1), nil},
		{"POST", "/api/v1/labels", map[string]any{"name": "x"}},
		{"PUT", "/api/v1/users/" + itoa(u1) + "/labels", map[string]any{"label_ids": []int64{}}},
	} {
		if code := scoped.do(c.method, c.path, c.body, nil); code != 403 {
			t.Errorf("scoped %s %s: %d, want 403", c.method, c.path, code)
		}
	}

	// A viewer can read but not change.
	viewer := e.account(a, "peopleviewer", "viewer", nil)
	if code := viewer.do("GET", "/api/v1/people", nil, nil); code != 200 {
		t.Fatalf("viewer list: %d", code)
	}
	if code := viewer.do("POST", "/api/v1/people", map[string]any{"name": "x"}, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}

	// Rename, unlink, delete. Deleting unlinks and keeps accounts and history.
	if code := a.do("PATCH", "/api/v1/people/"+pid, map[string]any{"name": "Alice B."}, &p); code != 200 || p.Name != "Alice B." {
		t.Fatalf("rename: %d %+v", code, p)
	}
	if code := a.do("DELETE", "/api/v1/people/"+pid+"/accounts/"+itoa(u2), nil, &p); code != 200 || len(p.Accounts) != 1 {
		t.Fatalf("unlink: %d %+v", code, p)
	}
	if code := a.do("DELETE", "/api/v1/people/"+pid, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if auditCount(e, "person.unlinked") != 2 || auditCount(e, "person.deleted") != 1 || auditCount(e, "person.updated") != 1 {
		t.Fatal("unlink/delete not audited")
	}
	var users, plays int
	e.db.R.QueryRow(`SELECT COUNT(*) FROM media_users`).Scan(&users)
	e.db.R.QueryRow(`SELECT COUNT(*) FROM plays`).Scan(&plays)
	if users != 3 || plays != 5 {
		t.Fatalf("delete removed data: users=%d plays=%d", users, plays)
	}
}

func TestLabelsAPI(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1, s2 := e.addServer(a, "One"), e.addServer(a, "Two")
	u1 := e.mediaUser(s1, "alice", false, 1)
	u2 := e.mediaUser(s2, "bob", false, 2)
	var fam, kids struct{ ID int64 }
	if code := a.do("POST", "/api/v1/labels", map[string]any{"name": "Family", "kind": "group", "color": "#336699"}, &fam); code != 201 {
		t.Fatalf("create group: %d", code)
	}
	a.do("POST", "/api/v1/labels", map[string]any{"name": "Kids"}, &kids)
	if code := a.do("POST", "/api/v1/labels", map[string]any{"name": "kids"}, nil); code != 400 {
		t.Fatalf("duplicate: %d", code)
	}
	for _, u := range []int64{u1, u2} {
		if code := a.do("PUT", "/api/v1/users/"+itoa(u)+"/labels", map[string]any{"label_ids": []int64{fam.ID, kids.ID}}, nil); code != 200 {
			t.Fatalf("assign: %d", code)
		}
	}
	var ul struct {
		Total int64
		Items []struct {
			Labels []struct{ Name string }
		}
	}
	a.do("GET", "/api/v1/users?label_id="+itoa(kids.ID), nil, &ul)
	if ul.Total != 2 || len(ul.Items[0].Labels) != 2 {
		t.Fatalf("users by label: %+v", ul)
	}
	var hist struct{ Total int64 }
	a.do("GET", "/api/v1/history?label_id="+itoa(fam.ID), nil, &hist)
	if hist.Total != 3 {
		t.Fatalf("history by group = %d", hist.Total)
	}
	scoped := e.account(a, "scopedlabels", "operator", []int64{s2})
	var labels struct {
		Items []struct {
			Name    string
			Members int64
		}
	}
	scoped.do("GET", "/api/v1/labels", nil, &labels)
	if len(labels.Items) != 2 || labels.Items[0].Members != 1 {
		t.Fatalf("scoped labels: %+v", labels.Items)
	}
	scoped.do("GET", "/api/v1/history?label_id="+itoa(fam.ID), nil, &hist)
	if hist.Total != 2 {
		t.Fatalf("scoped history by group = %d", hist.Total)
	}
	if code := a.do("DELETE", "/api/v1/labels/"+itoa(kids.ID), nil, nil); code != 200 {
		t.Fatalf("delete label: %d", code)
	}
	if auditCount(e, "label.created") != 2 || auditCount(e, "media_user.labels_set") != 2 || auditCount(e, "label.deleted") != 1 {
		t.Fatal("label changes not audited")
	}
}

func TestServerSideEnableDisable(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	resetFakeUserManager()
	t.Cleanup(func() { resetFakeUserManager() })
	s1, s2 := e.addServer(a, "One"), e.addServer(a, "Two")
	bob := e.mediaUser(s1, "bob", false, 0)
	boss := e.mediaUser(s1, "boss", true, 0)
	carol := e.mediaUser(s2, "carol", false, 0)

	var prof struct{ Management Management }
	a.do("GET", "/api/v1/users/"+itoa(bob), nil, &prof)
	if !prof.Management.Available {
		t.Fatalf("management = %+v", prof.Management)
	}
	a.do("GET", "/api/v1/users/"+itoa(boss), nil, &prof)
	if prof.Management.Available || !strings.Contains(prof.Management.Reason, "Administrator") {
		t.Fatalf("admin management = %+v", prof.Management)
	}

	// The server's worker connects asynchronously after it is added.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := e.tracker.Provider(s1); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server never connected")
		}
	}

	path := "/api/v1/users/" + itoa(bob)
	if code := a.do("POST", path+"/disable", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed: %d", code)
	}
	if code := a.do("POST", path+"/disable", map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("disable: %d", code)
	}
	var disabled bool
	e.db.R.QueryRow(`SELECT is_disabled FROM media_users WHERE id=?`, bob).Scan(&disabled)
	if !disabled || auditCount(e, "media_user.disabled") != 1 {
		t.Fatalf("disabled=%v audit=%d", disabled, auditCount(e, "media_user.disabled"))
	}
	if code := a.do("POST", path+"/enable", map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("enable: %d", code)
	}
	if code := a.do("POST", "/api/v1/users/"+itoa(boss)+"/disable", map[string]any{"confirm": true}, nil); code != 409 {
		t.Fatalf("disable admin: %d", code)
	}
	if got := strings.Join(resetFakeUserManager(), ","); got != "disable:r-bob,enable:r-bob" {
		t.Fatalf("provider calls = %s", got)
	}

	// The server refusing is reported, and nothing is recorded as changed.
	fakeUserManager.mu.Lock()
	fakeUserManager.err = &providers.Error{Kind: providers.ErrUnsupported, Hint: "Cannot disable the last enabled user."}
	fakeUserManager.mu.Unlock()
	var eb errorBody
	if code := a.do("POST", path+"/disable", map[string]any{"confirm": true}, &eb); code != 409 || !strings.Contains(eb.Error.Message, "last enabled") {
		t.Fatalf("refused: %d %+v", code, eb)
	}
	resetFakeUserManager()

	// Scope: an account limited to server one cannot reach server two's users.
	scoped := e.account(a, "scopedmanager", "admin", []int64{s1})
	if code := scoped.do("POST", "/api/v1/users/"+itoa(carol)+"/disable", map[string]any{"confirm": true}, nil); code != 404 {
		t.Fatalf("scoped out-of-scope disable: %d", code)
	}
	if code := scoped.do("POST", path+"/disable", map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("scoped in-scope disable: %d", code)
	}
	// Without users.manage: refused.
	op := e.account(a, "opnomanage", "operator", nil)
	if code := op.do("POST", path+"/enable", map[string]any{"confirm": true}, nil); code != 403 {
		t.Fatalf("operator enable: %d", code)
	}

	// A server without the capability shows the reason and refuses.
	caps, _ := json.Marshal(providers.Capabilities{providers.CapUserManagement: {Support: providers.SupportUnavailable, Note: "No endpoint for this."}})
	if _, err := e.db.W.Exec(`UPDATE servers SET capabilities=? WHERE id=?`, string(caps), s2); err != nil {
		t.Fatal(err)
	}
	a.do("GET", "/api/v1/users/"+itoa(carol), nil, &prof)
	if prof.Management.Available || prof.Management.Reason != "No endpoint for this." {
		t.Fatalf("unsupported management = %+v", prof.Management)
	}
	if code := a.do("POST", "/api/v1/users/"+itoa(carol)+"/disable", map[string]any{"confirm": true}, nil); code != 409 {
		t.Fatalf("disable without capability: %d", code)
	}
	if calls := resetFakeUserManager(); len(calls) != 1 {
		t.Fatalf("provider calls = %v", calls)
	}
}

func TestPeopleAutoLinkSettingAndProfile(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1, s2 := e.addServer(a, "One"), e.addServer(a, "Two")
	e.mediaUser(s1, "dana", false, 2)
	e.mediaUser(s2, "Dana", false, 1)

	var set struct {
		AutoLink bool `json:"auto_link"`
		Linked   int
	}
	if code := a.do("GET", "/api/v1/people/settings", nil, &set); code != 200 || !set.AutoLink {
		t.Fatalf("default setting: %d %+v", code, set)
	}
	a.do("PUT", "/api/v1/people/settings", map[string]any{"auto_link": false}, &set)
	if set.AutoLink || set.Linked != 0 {
		t.Fatalf("off: %+v", set)
	}
	a.do("PUT", "/api/v1/people/settings", map[string]any{"auto_link": true}, &set)
	if !set.AutoLink || set.Linked != 2 {
		t.Fatalf("on: %+v", set)
	}
	if auditCount(e, "person.auto_created") != 1 || auditCount(e, "person.auto_linked") != 2 || auditCount(e, "people.settings_updated") != 2 {
		t.Fatal("automatic links not audited")
	}

	var dir struct {
		Total int
		Items []struct {
			Kind     string
			PersonID *int64 `json:"person_id"`
			Plays    int64
			Accounts []struct{ ID int64 }
		}
	}
	a.do("GET", "/api/v1/people/directory", nil, &dir)
	if dir.Total != 1 || dir.Items[0].Kind != "person" || len(dir.Items[0].Accounts) != 2 || dir.Items[0].Plays != 3 {
		t.Fatalf("directory: %+v", dir)
	}
	var pr struct {
		Profile struct {
			Totals  struct{ Plays int64 }
			Servers []struct {
				ServerID int64 `json:"server_id"`
			}
		}
		Recent []struct{ ID int64 }
	}
	if code := a.do("GET", "/api/v1/people/"+itoa(*dir.Items[0].PersonID)+"/profile", nil, &pr); code != 200 ||
		pr.Profile.Totals.Plays != 3 || len(pr.Profile.Servers) != 2 || len(pr.Recent) != 3 {
		t.Fatalf("profile: %d %+v", code, pr)
	}
}

func TestListSortParameters(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1 := e.addServer(a, "One")
	e.mediaUser(s1, "busy", false, 5)
	e.mediaUser(s1, "Adam", false, 1)
	e.mediaUser(s1, "quiet", false, 0)

	for path, want := range map[string]string{
		"/api/v1/users?sort=plays_desc":            "busy,Adam,quiet",
		"/api/v1/users?sort=plays_asc":             "quiet,Adam,busy",
		"/api/v1/users?sort=name":                  "Adam,busy,quiet",
		"/api/v1/users?sort=name_desc":             "quiet,busy,Adam",
		"/api/v1/people/directory?sort=plays_desc": "busy,Adam,quiet",
		"/api/v1/people/directory?sort=plays_asc":  "quiet,Adam,busy",
		"/api/v1/people/directory?sort=name_asc":   "Adam,busy,quiet",
	} {
		var out struct{ Items []struct{ Name string } }
		if code := a.do("GET", path, nil, &out); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		var names []string
		for _, it := range out.Items {
			names = append(names, it.Name)
		}
		if got := strings.Join(names, ","); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	// The second page continues the first one's order.
	var page struct{ Items []struct{ Name string } }
	a.do("GET", "/api/v1/users?sort=plays_desc&limit=1&offset=1", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Name != "Adam" {
		t.Errorf("second page: %+v", page.Items)
	}
	for _, path := range []string{"/api/v1/users?sort=password", "/api/v1/users?sort=plays_up", "/api/v1/people/directory?sort=x"} {
		if code := a.do("GET", path, nil, nil); code != 400 {
			t.Errorf("%s: %d, want 400", path, code)
		}
	}

	for sort, asc := range map[string]bool{"watched_asc": true, "watched_desc": false} {
		var h struct {
			Items []struct {
				Watched int64 `json:"watched_ms"`
			}
		}
		if code := a.do("GET", "/api/v1/history?sort="+sort, nil, &h); code != 200 || len(h.Items) != 6 {
			t.Fatalf("history %s: %d, %d rows", sort, code, len(h.Items))
		}
		for i := 1; i < len(h.Items); i++ {
			if d := h.Items[i].Watched - h.Items[i-1].Watched; asc && d < 0 || !asc && d > 0 {
				t.Errorf("history %s is out of order at %d", sort, i)
			}
		}
	}
}
