package people

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

type fixture struct {
	db *database.DB
	st *Store
	// servers 1..3, users by name@server
	users map[string]int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{db: db, st: New(db), users: map[string]int64{}}
	for i, name := range []string{"Alpha", "Beta", "Gamma"} {
		if _, err := db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			i+1, name, "jellyfin", "http://192.0.2.1", []byte{1}, 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	add := func(server int64, name string, plays int) {
		res, err := db.W.Exec(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at,last_activity_at) VALUES(?,?,?,?,?,?)`,
			server, name, name, 1, 1, 1000+server)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		f.users[name+"@"+string(rune('0'+server))] = id
		for i := 0; i < plays; i++ {
			if _, err := db.W.Exec(`INSERT INTO plays(server_id,media_user_id,user_name,started_at,last_seen_at,watched_ms,state) VALUES(?,?,?,?,?,?, 'ended')`,
				server, id, name, 100+i, 200+i, 60_000); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(1, "alice", 2)
	add(2, "Alice ", 3)
	add(3, "ALICE", 1)
	add(1, "bob", 1)
	add(2, "carol", 0)
	return f
}

func TestPeopleLinkScopeAndDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a1, a2, a3 := f.users["alice@1"], f.users["Alice @2"], f.users["ALICE@3"]

	id, linked, err := f.st.Create(ctx, "  Alice  ", "", []int64{a1, a2, a1})
	if err != nil || len(linked) != 2 {
		t.Fatalf("create: %v %+v", err, linked)
	}
	p, err := f.st.Get(ctx, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Alice" || len(p.Accounts) != 2 || p.Plays != 5 || p.WatchedMS != 5*60_000 {
		t.Fatalf("person = %+v", p)
	}

	// A scoped caller sees only accounts in scope, with totals over those.
	p, err = f.st.Get(ctx, id, []int64{2})
	if err != nil || len(p.Accounts) != 1 || p.Plays != 3 || p.Accounts[0].ServerID != 2 {
		t.Fatalf("scoped person = %+v %v", p, err)
	}
	// A person with no account in scope does not exist for that caller.
	if _, err := f.st.Get(ctx, id, []int64{3}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out of scope: %v", err)
	}
	list, _ := f.st.List(ctx, []int64{3})
	if len(list) != 0 {
		t.Fatalf("scoped list leaked: %+v", list)
	}
	empty, _, err := f.st.Create(ctx, "Nobody", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = f.st.List(ctx, nil)
	if len(list) != 2 {
		t.Fatalf("unscoped list = %+v", list)
	}
	list, _ = f.st.List(ctx, []int64{1})
	if len(list) != 1 || list[0].ID != id || len(list[0].Accounts) != 1 {
		t.Fatalf("scope 1 list = %+v", list)
	}

	// Linking an account that belongs to another person is refused.
	var le *LinkedError
	if _, err := f.st.Link(ctx, empty, a1); !errors.As(err, &le) || le.PersonName != "Alice" {
		t.Fatalf("relink: %v", err)
	}
	if _, err := f.st.Link(ctx, id, a3); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Link(ctx, 999, a3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown person: %v", err)
	}
	if _, err := f.st.Unlink(ctx, id, a2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Unlink(ctx, id, a2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second unlink: %v", err)
	}

	// Deleting unlinks; accounts and history stay.
	unlinked, err := f.st.Delete(ctx, id)
	if err != nil || len(unlinked) != 2 {
		t.Fatalf("delete: %v %+v", err, unlinked)
	}
	var users, plays, linkedLeft int
	f.db.R.QueryRow(`SELECT COUNT(*), SUM(person_id IS NOT NULL) FROM media_users`).Scan(&users, &linkedLeft)
	f.db.R.QueryRow(`SELECT COUNT(*) FROM plays`).Scan(&plays)
	if users != 5 || linkedLeft != 0 || plays != 7 {
		t.Fatalf("after delete: users=%d linked=%d plays=%d", users, linkedLeft, plays)
	}
	if err := f.st.Update(ctx, id, nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update deleted: %v", err)
	}
	blank := " "
	if err := f.st.Update(ctx, empty, &blank, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank name: %v", err)
	}
}

func TestCreateIsAtomic(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.st.Create(ctx, "A", "", []int64{f.users["alice@1"]}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.st.Create(ctx, "B", "", []int64{f.users["bob@1"], f.users["alice@1"]}); err == nil {
		t.Fatal("linked an account twice")
	}
	var n int
	f.db.R.QueryRow(`SELECT COUNT(*) FROM people`).Scan(&n)
	var bob *int64
	f.db.R.QueryRow(`SELECT person_id FROM media_users WHERE id=?`, f.users["bob@1"]).Scan(&bob)
	if n != 1 || bob != nil {
		t.Fatalf("failed create left people=%d bob=%v", n, bob)
	}
}

func TestSuggestions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s, err := f.st.Suggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// alice on three servers (case and spaces ignored); bob and carol are alone.
	if len(s) != 1 || len(s[0].Accounts) != 3 || s[0].PersonID != nil || s[0].Reason != "Same name on 3 servers" {
		t.Fatalf("suggestions = %+v", s)
	}
	// Suggestions never link anything.
	var linked int
	f.db.R.QueryRow(`SELECT COUNT(*) FROM media_users WHERE person_id IS NOT NULL`).Scan(&linked)
	if linked != 0 {
		t.Fatal("suggestions linked accounts")
	}

	id, _, _ := f.st.Create(ctx, "Alice", "", []int64{f.users["alice@1"], f.users["Alice @2"]})
	s, _ = f.st.Suggestions(ctx)
	if len(s) != 1 || s[0].PersonID == nil || *s[0].PersonID != id || s[0].PersonName != "Alice" {
		t.Fatalf("suggestion to extend = %+v", s)
	}
	f.st.Link(ctx, id, f.users["ALICE@3"])
	if s, _ = f.st.Suggestions(ctx); len(s) != 0 {
		t.Fatalf("all linked, still suggested: %+v", s)
	}

	// Accounts an administrator split between two people are not suggested.
	f.st.Unlink(ctx, id, f.users["ALICE@3"])
	f.st.Unlink(ctx, id, f.users["Alice @2"])
	other, _, _ := f.st.Create(ctx, "Other Alice", "", []int64{f.users["Alice @2"]})
	_ = other
	if s, _ = f.st.Suggestions(ctx); len(s) != 0 {
		t.Fatalf("split people suggested: %+v", s)
	}
}

func TestLabelsAndGroups(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	fam, err := f.st.CreateLabel(ctx, LabelInput{Name: str("Family"), Kind: str(KindGroup), Color: str("#aabbcc")})
	if err != nil {
		t.Fatal(err)
	}
	friends, _ := f.st.CreateLabel(ctx, LabelInput{Name: str("Friends"), Kind: str(KindGroup)})
	kids, _ := f.st.CreateLabel(ctx, LabelInput{Name: str("Kids")})
	vip, _ := f.st.CreateLabel(ctx, LabelInput{Name: str("VIP")})

	if _, err := f.st.CreateLabel(ctx, LabelInput{Name: str("family")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := f.st.CreateLabel(ctx, LabelInput{Name: str("X"), Color: str("red;}")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad color: %v", err)
	}
	if _, err := f.st.CreateLabel(ctx, LabelInput{Name: str("X"), Kind: str("team")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad kind: %v", err)
	}

	alice, bob := f.users["alice@1"], f.users["Alice @2"]
	if _, _, err := f.st.SetUserLabels(ctx, alice, []int64{fam, friends}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two groups: %v", err)
	}
	if _, after, err := f.st.SetUserLabels(ctx, alice, []int64{fam, kids}); err != nil || len(after) != 2 || after[0].Kind != KindGroup {
		t.Fatalf("set: %v %+v", err, after)
	}
	if _, _, err := f.st.SetUserLabels(ctx, bob, []int64{friends, kids}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.st.SetUserLabels(ctx, alice, []int64{999}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown label: %v", err)
	}

	// Members are counted in scope.
	l, _ := f.st.GetLabel(ctx, kids, nil)
	ls, _ := f.st.GetLabel(ctx, kids, []int64{2})
	if l.Members != 2 || ls.Members != 1 {
		t.Fatalf("members = %d / scoped %d", l.Members, ls.Members)
	}

	// Kids cannot become a group while its members are already in groups.
	if err := f.st.UpdateLabel(ctx, kids, LabelInput{Kind: str(KindGroup)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("label to group with clash: %v", err)
	}
	if err := f.st.UpdateLabel(ctx, vip, LabelInput{Kind: str(KindGroup), Name: str("VIPs")}); err != nil {
		t.Fatal(err)
	}

	lab, members, err := f.st.DeleteLabel(ctx, kids)
	if err != nil || members != 2 || lab.Name != "Kids" {
		t.Fatalf("delete: %v %d %+v", err, members, lab)
	}
	m, _ := f.st.UserLabels(ctx, []int64{alice, bob})
	if len(m[alice]) != 1 || len(m[bob]) != 1 {
		t.Fatalf("after delete: %+v", m)
	}
}
