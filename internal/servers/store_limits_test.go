package servers

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

func TestStreamLimits(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "waywatch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, err := security.NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	st := NewStore(db, box)
	n := func(v int) *int { return &v }
	in := Input{Name: "a", Provider: providers.KindEmby, URL: "http://10.0.0.2:8096", APIKey: "k"}
	id, err := st.Create(ctx, in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(step string, streams, transcodes int) {
		t.Helper()
		s, err := st.Get(ctx, id)
		if err != nil || s.MaxStreams != streams || s.MaxVideoTranscodes != transcodes {
			t.Fatalf("%s: got %+v, %v; want %d and %d", step, s, err, streams, transcodes)
		}
	}
	check("created without limits", 0, 0)
	in.MaxStreams, in.MaxVideoTranscodes = n(4), n(3)
	if err := st.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	check("set", 4, 3)
	in.MaxStreams, in.MaxVideoTranscodes = nil, n(0)
	if err := st.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	check("one left out, one cleared", 4, 0)
	for _, bad := range []int{-1, maxLimit + 1} {
		in.MaxStreams = n(bad)
		if err := st.Update(ctx, id, in); err == nil {
			t.Errorf("%d accepted", bad)
		}
	}
}
