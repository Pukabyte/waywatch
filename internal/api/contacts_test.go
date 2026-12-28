package api

import (
	"strings"
	"testing"
)

func TestUserContacts(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1, s2 := e.addServer(a, "One"), e.addServer(a, "Two")
	u1, u2 := e.mediaUser(s1, "alice", false, 1), e.mediaUser(s2, "alice", false, 1)
	var person personOut
	a.do("POST", "/api/v1/people", map[string]any{"name": "Alice", "user_ids": []int64{u1, u2}}, &person)

	if code := a.do("PUT", "/api/v1/whmcs/settings", map[string]any{"admin_url": "javascript:x"}, nil); code != 400 {
		t.Fatalf("bad address: %d", code)
	}
	if code := a.do("PUT", "/api/v1/whmcs/settings", map[string]any{"admin_url": "https://b.example/admin"}, nil); code != 200 {
		t.Fatalf("address: %d", code)
	}
	path := "/api/v1/users/" + itoa(u1)
	if code := a.do("PUT", path+"/whmcs", map[string]any{"client_id": 0}, nil); code != 400 {
		t.Fatalf("client 0: %d", code)
	}
	if code := a.do("PUT", path+"/whmcs", map[string]any{"client_id": 4242, "all_linked": true}, nil); code != 200 {
		t.Fatalf("client: %d", code)
	}
	if code := a.do("PUT", path+"/email", map[string]any{"email": "alice@example.test"}, nil); code != 200 {
		t.Fatalf("email: %d", code)
	}

	type email struct{ Address string }
	var prof struct {
		User struct {
			Client *int64 `json:"whmcs_client_id"`
		}
		Emails []email
		Link   string `json:"whmcs_link"`
	}
	a.do("GET", "/api/v1/users/"+itoa(u2), nil, &prof)
	if prof.User.Client == nil || *prof.User.Client != 4242 || !strings.HasSuffix(prof.Link, "userid={id}") {
		t.Fatalf("linked account: %+v", prof)
	}
	var pers struct{ Emails []email }
	a.do("GET", "/api/v1/people/"+itoa(person.ID)+"/profile", nil, &pers)
	if len(pers.Emails) != 1 || pers.Emails[0].Address != "alice@example.test" {
		t.Fatalf("person emails: %+v", pers)
	}

	// Both lists find an account by client ID and by address.
	count := func(c *client, path string) int64 {
		var out struct{ Total int64 }
		if code := c.do("GET", path, nil, &out); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		return out.Total
	}
	for path, want := range map[string]int64{
		"/api/v1/users?q=4242": 2, "/api/v1/users?q=example.test": 1, "/api/v1/people/directory?q=4242": 1,
		"/api/v1/people/directory?q=Example.test": 1, "/api/v1/users?q=424": 0,
	} {
		if got := count(a, path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}

	// Without users.manage an address is neither shown nor searchable.
	viewer := e.account(a, "contactviewer", "viewer", nil)
	viewer.do("GET", path, nil, &prof)
	if len(prof.Emails) != 0 {
		t.Fatalf("viewer sees %+v", prof.Emails)
	}
	viewer.do("GET", "/api/v1/people/"+itoa(person.ID)+"/profile", nil, &pers)
	if len(pers.Emails) != 0 || count(viewer, "/api/v1/users?q=example.test") != 0 || count(viewer, "/api/v1/people/directory?q=example.test") != 0 {
		t.Fatal("viewer can find addresses")
	}

	// A manager limited to one server stays within it.
	scoped := e.account(a, "scopedcontacts", "admin", []int64{s1})
	for _, c := range []struct {
		path string
		body map[string]any
		want int
	}{
		{"/api/v1/users/" + itoa(u2) + "/email", map[string]any{"email": ""}, 404},
		{"/api/v1/users/" + itoa(u2) + "/whmcs", map[string]any{"client_id": 1}, 404},
		{path + "/whmcs", map[string]any{"client_id": 1, "all_linked": true}, 403},
		{path + "/whmcs", map[string]any{"client_id": 1}, 200},
		{"/api/v1/whmcs/settings", map[string]any{"admin_url": ""}, 403},
		{"/api/v1/people/settings", map[string]any{"server_emails": true}, 403},
	} {
		if code := scoped.do("PUT", c.path, c.body, nil); code != c.want {
			t.Errorf("scoped PUT %s: %d, want %d", c.path, code, c.want)
		}
	}
	var leaked int
	e.db.R.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE details LIKE '%example.test%'`).Scan(&leaked)
	if leaked != 0 || auditCount(e, "media_user.email_set") != 1 || auditCount(e, "media_user.whmcs_set") != 3 {
		t.Fatalf("audit: leaked=%d", leaked)
	}
}
