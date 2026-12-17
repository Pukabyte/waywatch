package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// The web UI renders widgets from its own copy of the catalog; both must
// accept exactly the same layouts.
func TestCatalogMatchesFrontend(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "lib", "dashboard", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ui CatalogDoc
	if err := json.Unmarshal(raw, &ui); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ui, Catalog) {
		want, _ := json.MarshalIndent(Catalog, "", "\t")
		t.Fatalf("frontend/src/lib/dashboard/catalog.json differs from dashboard.Catalog; it should be:\n%s", want)
	}
}

func TestCatalogIsConsistent(t *testing.T) {
	for id, w := range Catalog.Widgets {
		if !keyPattern.MatchString(id) {
			t.Errorf("%s: id is not a valid key", id)
		}
		if len(w.Sizes) == 0 {
			t.Errorf("%s: no sizes", id)
		}
		for _, sz := range w.Sizes {
			if !slices.Contains(Catalog.Sizes, sz) {
				t.Errorf("%s: unknown size %q", id, sz)
			}
		}
		for name, st := range w.Settings {
			switch st.Type {
			case SettingEnum:
				if len(st.Values) == 0 {
					t.Errorf("%s.%s: enum without values", id, name)
				}
			case SettingInt:
				if st.Min > st.Max {
					t.Errorf("%s.%s: min > max", id, name)
				}
			case SettingServer:
			default:
				t.Errorf("%s.%s: unknown type %q", id, name, st.Type)
			}
		}
	}
}

func TestParseAcceptsAndNormalizes(t *testing.T) {
	l, err := Parse([]byte(`{"version":1,"widgets":[
		{"key":"a","type":"active-streams","size":"s"},
		{"key":"top-1","type":"top-media","size":"m","settings":{"kind":"show","range":"30d","limit":10.0,"server":3}},
		{"key":"b","type":"agent-hosts","size":"xl","settings":{}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Widgets) != 3 {
		t.Fatalf("widgets = %d", len(l.Widgets))
	}
	s := l.Widgets[1].Settings
	if s["limit"] != int64(10) || s["server"] != int64(3) || s["kind"] != "show" {
		t.Fatalf("settings not normalized: %#v", s)
	}
	if l.Widgets[2].Settings != nil {
		t.Fatalf("empty settings should be dropped: %#v", l.Widgets[2].Settings)
	}
	b, err := l.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"settings":{}`) || !strings.Contains(string(b), `"limit":10`) {
		t.Fatalf("encode: %s", b)
	}
	// An empty dashboard is allowed.
	if l, err := Parse([]byte(`{"version":1,"widgets":[]}`)); err != nil || len(l.Widgets) != 0 {
		t.Fatalf("empty: %v %v", l, err)
	}
	if l, err := Parse([]byte(`{"version":1}`)); err != nil || l.Widgets == nil {
		t.Fatalf("missing widgets: %v %v", l, err)
	}
}

func TestParseRefusesInvalidLayouts(t *testing.T) {
	many := make([]string, MaxWidgets+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"key":"w%d","type":"bandwidth","size":"s"}`, i)
	}
	big := `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s"}],"pad":"` + strings.Repeat("x", MaxBytes) + `"}`
	cases := map[string]string{
		"not json":          `{`,
		"trailing data":     `{"version":1,"widgets":[]} {}`,
		"wrong version":     `{"version":2,"widgets":[]}`,
		"unknown field":     `{"version":1,"widgets":[],"theme":"x"}`,
		"unknown item key":  `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s","color":"red"}]}`,
		"unknown type":      `{"version":1,"widgets":[{"key":"a","type":"weather","size":"s"}]}`,
		"unsupported size":  `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"xl"}]}`,
		"unknown size":      `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"huge"}]}`,
		"bad key":           `{"version":1,"widgets":[{"key":"A B","type":"bandwidth","size":"s"}]}`,
		"empty key":         `{"version":1,"widgets":[{"key":"","type":"bandwidth","size":"s"}]}`,
		"long key":          `{"version":1,"widgets":[{"key":"` + strings.Repeat("a", 33) + `","type":"bandwidth","size":"s"}]}`,
		"duplicate key":     `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s"},{"key":"a","type":"bandwidth","size":"s"}]}`,
		"unknown setting":   `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s","settings":{"limit":5}}]}`,
		"enum value":        `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"kind":"book"}}]}`,
		"enum type":         `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"kind":1}}]}`,
		"int too small":     `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"limit":2}}]}`,
		"int too large":     `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"limit":21}}]}`,
		"int fraction":      `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"limit":5.5}}]}`,
		"int as string":     `{"version":1,"widgets":[{"key":"a","type":"top-media","size":"s","settings":{"limit":"5"}}]}`,
		"server zero":       `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s","settings":{"server":0}}]}`,
		"server negative":   `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s","settings":{"server":-4}}]}`,
		"server as string":  `{"version":1,"widgets":[{"key":"a","type":"bandwidth","size":"s","settings":{"server":"1"}}]}`,
		"too many widgets":  `{"version":1,"widgets":[` + strings.Join(many, ",") + `]}`,
		"too large":         big,
		"widgets is object": `{"version":1,"widgets":{}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(body))
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Parse(%.80s) = %v, want a ValidationError", body, err)
			}
		})
	}
}

func openDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func addAccount(t *testing.T, db *database.DB, name string) int64 {
	t.Helper()
	res, err := db.W.Exec(`INSERT INTO accounts(username,password_hash,role_id,created_at,updated_at) VALUES(?,?,1,?,?)`, name, "x", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func mustParse(t *testing.T, s string) Layout {
	t.Helper()
	l, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestStoreResolvesAccountThenDefaultThenBuiltin(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	st := NewStore(db, nil)
	alice, bob := addAccount(t, db, "alice"), addAccount(t, db, "bob")

	r, err := st.Resolve(ctx, alice)
	if err != nil || r.Source != SourceBuiltin || r.Layout != nil || r.HasDefault || r.UpdatedAt != nil {
		t.Fatalf("fresh: %+v %v", r, err)
	}

	def := mustParse(t, `{"version":1,"widgets":[{"key":"a","type":"active-streams","size":"m"}]}`)
	if err := st.SaveDefault(ctx, def); err != nil {
		t.Fatal(err)
	}
	r, _ = st.Resolve(ctx, alice)
	if r.Source != SourceDefault || !r.HasDefault || len(r.Layout.Widgets) != 1 || r.Layout.Widgets[0].Size != "m" {
		t.Fatalf("default: %+v", r)
	}

	own := mustParse(t, `{"version":1,"widgets":[{"key":"x","type":"inbox","size":"s","settings":{"show":"unread","limit":5}}]}`)
	if err := st.Save(ctx, alice, own); err != nil {
		t.Fatal(err)
	}
	r, _ = st.Resolve(ctx, alice)
	if r.Source != SourceAccount || r.Layout.Widgets[0].Type != "inbox" || r.Layout.Widgets[0].Settings["limit"] != int64(5) || r.UpdatedAt == nil {
		t.Fatalf("own: %+v", r)
	}
	// Bob is unaffected.
	if r, _ := st.Resolve(ctx, bob); r.Source != SourceDefault {
		t.Fatalf("bob: %+v", r)
	}
	// Saving again replaces.
	if err := st.Save(ctx, alice, mustParse(t, `{"version":1,"widgets":[]}`)); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Resolve(ctx, alice); r.Source != SourceAccount || len(r.Layout.Widgets) != 0 {
		t.Fatalf("emptied: %+v", r)
	}

	if removed, err := st.Delete(ctx, alice); err != nil || !removed {
		t.Fatalf("delete: %v %v", removed, err)
	}
	if removed, _ := st.Delete(ctx, alice); removed {
		t.Fatal("second delete reported a removal")
	}
	if r, _ := st.Resolve(ctx, alice); r.Source != SourceDefault {
		t.Fatalf("after reset: %+v", r)
	}
	if removed, err := st.DeleteDefault(ctx); err != nil || !removed {
		t.Fatalf("delete default: %v %v", removed, err)
	}
	if r, _ := st.Resolve(ctx, alice); r.Source != SourceBuiltin || r.HasDefault {
		t.Fatalf("after default removed: %+v", r)
	}
}

func TestStoreSkipsStoredLayoutsThatNoLongerValidate(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	st := NewStore(db, nil)
	id := addAccount(t, db, "carol")
	if _, err := db.W.Exec(`INSERT INTO dashboard_layouts(account_id,layout,updated_at) VALUES(?,?,1)`, id,
		`{"version":1,"widgets":[{"key":"a","type":"retired-widget","size":"s"}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,1)`, defaultKey, `not json`); err != nil {
		t.Fatal(err)
	}
	r, err := st.Resolve(ctx, id)
	if err != nil || r.Source != SourceBuiltin || r.HasDefault {
		t.Fatalf("resolve: %+v %v", r, err)
	}
}

func TestLayoutsAreDeletedWithTheAccount(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	st := NewStore(db, nil)
	id := addAccount(t, db, "dave")
	if err := st.Save(ctx, id, mustParse(t, `{"version":1,"widgets":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`DELETE FROM accounts WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRow(`SELECT COUNT(*) FROM dashboard_layouts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left: %d %v", n, err)
	}
}
