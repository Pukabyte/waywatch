package sessions

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// The address filter is applied before an address is written, on insert
// and on every update, so a play restored with an older address is
// rewritten under the current setting.
func TestAddressFilterAppliesToStoredPlays(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.W.Exec(`INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('s','jellyfin','http://h',x'00',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := res.LastInsertId()
	st := NewStore(db)
	st.AddressFilter = func(a string) string {
		if i := strings.LastIndex(a, "."); i > 0 {
			return a[:i] + ".0/24"
		}
		return a
	}
	now := time.Now().UTC()
	p := &Play{ServerID: sid, SessionID: "s1", UserID: "u", UserName: "u", RemoteAddress: "203.0.113.9",
		Item: providers.MediaItem{ID: "i", Type: providers.ItemMovie, Title: "T"}, StartedAt: now, LastSeenAt: now, State: providers.StatePlaying}
	live := &Play{}
	if err := st.Apply(ctx, sid, []Change{{Kind: ChangeStarted, Play: p, Live: live}}); err != nil {
		t.Fatal(err)
	}
	var ip string
	if err := db.R.QueryRow(`SELECT ip_address FROM plays WHERE id=?`, live.DBID).Scan(&ip); err != nil || ip != "203.0.113.0/24" {
		t.Fatalf("inserted %q %v", ip, err)
	}
	st.AddressFilter = func(string) string { return "" }
	upd := *p
	upd.DBID = live.DBID
	upd.RemoteAddress = "203.0.113.9"
	if err := st.Apply(ctx, sid, []Change{{Kind: ChangeUpdated, Play: &upd, Live: live}}); err != nil {
		t.Fatal(err)
	}
	if err := db.R.QueryRow(`SELECT ip_address FROM plays WHERE id=?`, live.DBID).Scan(&ip); err != nil || ip != "" {
		t.Fatalf("updated %q %v", ip, err)
	}
}
