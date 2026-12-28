package sessions

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// A stored play knows the user's row and profile, also after a restart.
func TestPlayCarriesUserAndProfile(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'s','silo','http://h',x'00',0,0)`); err != nil {
		t.Fatal(err)
	}
	st, m := NewStore(db), NewMachine(1, DefaultConfig())
	s := sess("s1", "i1", 0, providers.StatePlaying)
	s.UserID, s.UserName, s.ProfileName = "7", "bob", "Kids"
	if err := st.Apply(ctx, 1, m.Observe(t0, []providers.Session{s})); err != nil {
		t.Fatal(err)
	}
	var want int64
	if err := db.R.QueryRow(`SELECT id FROM media_users WHERE remote_id='7'`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	for _, p := range m.active {
		if p.MediaUserID != want {
			t.Fatalf("live play user = %d, want %d", p.MediaUserID, want)
		}
	}
	plays, err := st.LoadActive(ctx, 1)
	if err != nil || len(plays) != 1 || plays[0].MediaUserID != want || plays[0].ProfileName != "Kids" {
		t.Fatalf("restored = %+v %v", plays, err)
	}
}
