package servers

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

type testObserverFactory struct{ removed int64 }

func (f *testObserverFactory) ForServer(int64, providers.Kind) providers.Observer {
	return testObserver{}
}
func (f *testObserverFactory) RemoveServer(id int64) { f.removed = id }

type testObserver struct{}

func (testObserver) Observe(providers.OperationObservation) {}

func TestValidateLocalDBPath(t *testing.T) {
	for _, ok := range []string{"", "/media-db/library.db", `C:\data\library.db`, "C:/data/library.db"} {
		if err := ValidateLocalDBPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"library.db", "./x.db", "/a\x00b", "/" + string(make([]byte, 0)) + func() string {
		b := make([]byte, 1100)
		for i := range b {
			b[i] = 'a'
		}
		return string(b)
	}()} {
		if err := ValidateLocalDBPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateLocalDBValue(t *testing.T) {
	for _, ok := range []string{"", "/a/b.db", "postgres://u:p@h:5432/silo", "postgresql://h/silo?sslmode=disable"} {
		if err := ValidateLocalDBValue(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"rel.db", "postgres://", "postgres://h", "postgres://h/", "postgres://u:p@/db", "postgres://h/" + strings.Repeat("a", 2100)} {
		if err := ValidateLocalDBValue(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestProviderConfigGetsCurrentObserverAndDeleteRemovesIt(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "waywatch.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := NewStore(db, box)
	factory := &testObserverFactory{}
	st.SetProviderObserver(factory)
	id, err := st.Create(ctx, Input{Name: "Plex", Provider: providers.KindPlex, URL: "http://127.0.0.1:32400", APIKey: "test"}, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	_, cfg, err := st.ProviderConfig(ctx, id)
	if err != nil || cfg.Observer == nil {
		t.Fatalf("config observer=%v err=%v", cfg.Observer, err)
	}
	if err := st.Delete(ctx, id); err != nil || factory.removed != id {
		t.Fatalf("delete err=%v removed=%d", err, factory.removed)
	}
}
