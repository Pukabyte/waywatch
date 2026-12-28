package people

import (
	"context"
	"strings"
	"testing"
)

func (f *fixture) personOf(t *testing.T, key string) *int64 {
	t.Helper()
	var p *int64
	if err := f.db.R.QueryRow(`SELECT person_id FROM media_users WHERE id=?`, f.users[key]).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAutoLinkCreatesOnePersonAcrossServers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	changes, err := f.st.AutoLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 {
		t.Fatalf("changes = %d, want 3", len(changes))
	}
	a, b, c := f.personOf(t, "alice@1"), f.personOf(t, "Alice @2"), f.personOf(t, "ALICE@3")
	if a == nil || b == nil || c == nil || *a != *b || *b != *c {
		t.Fatalf("alice accounts not in one person: %v %v %v", a, b, c)
	}
	if f.personOf(t, "bob@1") != nil || f.personOf(t, "carol@2") != nil {
		t.Fatal("unmatched accounts were linked")
	}
	var auto int
	f.db.R.QueryRow(`SELECT COUNT(*) FROM media_users WHERE auto_linked=1`).Scan(&auto)
	if auto != 3 {
		t.Fatalf("auto_linked = %d", auto)
	}
	// Idempotent.
	if changes, err = f.st.AutoLink(ctx); err != nil || len(changes) != 0 {
		t.Fatalf("second run: %v %v", changes, err)
	}
}

func TestAutoLinkNeverMergesTwoAccountsOfOneServer(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// A second "Alice" on server 1 makes the name ambiguous there.
	if _, err := f.db.W.Exec(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(1,'x','ALICE',1,1)`); err != nil {
		t.Fatal(err)
	}
	changes, err := f.st.AutoLink(ctx)
	if err != nil || len(changes) != 0 {
		t.Fatalf("ambiguous name linked: %v %v", changes, err)
	}
	var n int
	f.db.R.QueryRow(`SELECT COUNT(*) FROM people`).Scan(&n)
	if n != 0 {
		t.Fatalf("people = %d", n)
	}
}

func TestAutoLinkRespectsUnlinkAndDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.AutoLink(ctx); err != nil {
		t.Fatal(err)
	}
	pid := *f.personOf(t, "alice@1")
	if _, err := f.st.Unlink(ctx, pid, f.users["ALICE@3"]); err != nil {
		t.Fatal(err)
	}
	if changes, _ := f.st.AutoLink(ctx); len(changes) != 0 {
		t.Fatalf("unlinked account relinked: %v", changes)
	}
	if f.personOf(t, "ALICE@3") != nil {
		t.Fatal("ALICE@3 linked again")
	}
	// Deleting the person ignores the rest too.
	if _, err := f.st.Delete(ctx, pid); err != nil {
		t.Fatal(err)
	}
	if changes, _ := f.st.AutoLink(ctx); len(changes) != 0 {
		t.Fatalf("deleted person's accounts relinked: %v", changes)
	}
	// An explicit link lifts the ignore.
	id, _, err := f.st.Create(ctx, "Alice", "", []int64{f.users["ALICE@3"]})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	f.db.R.QueryRow(`SELECT COUNT(*) FROM people_link_ignores WHERE media_user_id=?`, f.users["ALICE@3"]).Scan(&n)
	if n != 0 || id == 0 {
		t.Fatalf("ignore not lifted: %d", n)
	}
}

func TestAutoLinkExtendsManualPersonWithoutMovingLinks(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id, _, err := f.st.Create(ctx, "Mum", "", []int64{f.users["alice@1"]})
	if err != nil {
		t.Fatal(err)
	}
	// Another person holds the server 3 account: a name shared by two people is left alone.
	other, _, err := f.st.Create(ctx, "Other", "", []int64{f.users["ALICE@3"]})
	if err != nil {
		t.Fatal(err)
	}
	if changes, _ := f.st.AutoLink(ctx); len(changes) != 0 {
		t.Fatalf("linked across two people: %v", changes)
	}
	if _, err := f.st.Delete(ctx, other); err != nil {
		t.Fatal(err)
	}
	// ALICE@3 is now ignored (deleted person); Alice @2 extends "Mum".
	changes, err := f.st.AutoLink(ctx)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes = %v %v", changes, err)
	}
	if p := f.personOf(t, "Alice @2"); p == nil || *p != id || changes[0].Created || changes[0].PersonName != "Mum" {
		t.Fatalf("not added to the manual person: %v %v", p, changes)
	}
	if p := f.personOf(t, "alice@1"); p == nil || *p != id {
		t.Fatal("manual link moved")
	}
}

func TestAutoLinkSetting(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if !f.st.AutoLinkEnabled(ctx) {
		t.Fatal("default must be on")
	}
	if err := f.st.SetAutoLinkEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if f.st.AutoLinkEnabled(ctx) {
		t.Fatal("still on")
	}
	AutoLinkJob(f.db, nil)(ctx) // log is not used while off
	if f.personOf(t, "alice@1") != nil {
		t.Fatal("linked while disabled")
	}
	f.st.SetAutoLinkEnabled(ctx, true)
}

func TestProfileAndDirectoryScope(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.AutoLink(ctx); err != nil {
		t.Fatal(err)
	}
	pid := *f.personOf(t, "alice@1")
	pr, err := f.st.Profile(ctx, pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Totals.Plays != 6 || len(pr.Servers) != 3 {
		t.Fatalf("totals %+v servers %d", pr.Totals, len(pr.Servers))
	}
	scoped, err := f.st.Profile(ctx, pid, []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if scoped.Totals.Plays != 3 || len(scoped.Servers) != 1 || len(scoped.Person.Accounts) != 1 {
		t.Fatalf("scoped leaked: %+v", scoped.Totals)
	}
	if _, err := f.st.Profile(ctx, pid, []int64{}); err != ErrNotFound {
		t.Fatalf("empty scope: %v", err)
	}
	items, total, err := f.st.Directory(ctx, nil, "", false, 0, "", 50, 0)
	if err != nil || total != 3 || len(items) != 3 { // alice person, bob, carol
		t.Fatalf("directory %d %v", total, err)
	}
	if items, total, _ = f.st.Directory(ctx, []int64{2}, "ali", false, 0, "", 50, 0); total != 1 || len(items[0].Accounts) != 1 {
		t.Fatalf("scoped directory %d", total)
	}
	names := func(sort string) []string {
		items, _, err := f.st.Directory(ctx, nil, "", false, 0, sort, 50, 0)
		if err != nil {
			t.Fatalf("%s: %v", sort, err)
		}
		var out []string
		for _, it := range items {
			out = append(out, it.Name)
		}
		return out
	}
	for _, key := range []string{"name", "plays", "watched"} {
		var prev *DirectoryEntry
		items, _, err := f.st.Directory(ctx, nil, "", false, 0, key+"_asc", 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			it := &items[i]
			if prev != nil && (key == "name" && strings.ToLower(prev.Name) > strings.ToLower(it.Name) ||
				key == "plays" && prev.Plays > it.Plays || key == "watched" && prev.WatchedMS > it.WatchedMS) {
				t.Errorf("%s_asc: %q before %q", key, prev.Name, it.Name)
			}
			prev = it
		}
	}
	if up, down := names("name_asc"), names("name_desc"); up[0] != down[2] || up[2] != down[0] {
		t.Errorf("name order: %v and %v", up, down)
	}
	if _, _, err := f.st.Directory(ctx, nil, "", false, 0, "secret_asc", 50, 0); err != ErrSort {
		t.Errorf("unknown sort: %v", err)
	}
}
