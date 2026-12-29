package people

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestNameMatch(t *testing.T) {
	for _, c := range []struct {
		name, q string
		want    int
	}{
		{"kkwok", "kkwok", matchExact},
		{"kkwok-trial-3068", "kkw", matchPrefix},
		{"trial kkwok", "kkw", matchWord},
		{"xkkwok", "kkw", matchInside},
		{"flanneryeric", "flaneryeric", matchTypo},
		{"malloricflair", "mallroic", matchTypo},
		{"tom flannery", "flanery", matchTypo},
		{"zoé müller", "müler", matchTypo},
		{"bob", "bab", matchNone},
		{"taako", "pumuka", matchNone},
		{"", "abcd", matchNone},
	} {
		if got := nameMatch(c.name, c.q); got != c.want {
			t.Errorf("nameMatch(%q, %q) = %d, want %d", c.name, c.q, got, c.want)
		}
	}
}

func TestSearch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	create := func(name string, users ...int64) int64 {
		t.Helper()
		id, _, err := f.st.Create(ctx, name, "", users)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	names := func(scope []int64, q string, limit, offset int) (string, int) {
		t.Helper()
		list, total, err := f.st.Search(ctx, scope, q, false, limit, offset)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, p := range list {
			out = append(out, p.Name)
		}
		return fmt.Sprint(out), total
	}
	create("Big Marlon")
	create("Marlon")
	create("Marlon Brown")
	create("Xmarlon")
	linked := create("Someone", f.users["alice@1"], f.users["Alice @2"])

	if got, n := names(nil, "MARLON", 10, 0); got != "[Marlon Marlon Brown Big Marlon Xmarlon]" || n != 4 {
		t.Errorf("closest first: %s %d", got, n)
	}
	if got, n := names(nil, "marlon", 2, 2); got != "[Big Marlon Xmarlon]" || n != 4 {
		t.Errorf("second page: %s %d", got, n)
	}
	if got, _ := names(nil, "marlno", 10, 0); got != "[Big Marlon Marlon Marlon Brown]" {
		t.Errorf("typo: %s", got)
	}
	if got, n := names(nil, "", 2, 0); got != "[Big Marlon Marlon]" || n != 5 {
		t.Errorf("everyone: %s %d", got, n)
	}
	// Found through an account, with the totals List gives.
	list, _, err := f.st.Search(ctx, nil, "alice", false, 10, 0)
	if err != nil || len(list) != 1 || list[0].ID != linked || len(list[0].Accounts) != 2 || list[0].Plays != 5 {
		t.Errorf("by account name: %+v %v", list, err)
	}
	// A scoped caller finds nobody through accounts it may not see.
	if got, n := names([]int64{3}, "", 10, 0); got != "[]" || n != 0 {
		t.Errorf("scope leaked: %s %d", got, n)
	}
	list, _, _ = f.st.Search(ctx, []int64{1}, "alice", false, 10, 0)
	if len(list) != 1 || len(list[0].Accounts) != 1 {
		t.Errorf("scoped: %+v", list)
	}
	all, _ := f.st.List(ctx, nil)
	if len(all) != 5 || !slices.IsSortedFunc(all, func(a, b Person) int { return slices.Compare([]string{a.Name}, []string{b.Name}) }) {
		t.Errorf("list: %+v", all)
	}
}
