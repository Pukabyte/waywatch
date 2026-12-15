package sessions

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type userListProvider struct{ users []providers.User }

func (p *userListProvider) Kind() providers.Kind { return providers.KindJellyfin }
func (p *userListProvider) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{}, nil
}
func (p *userListProvider) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	return nil, nil
}
func (p *userListProvider) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (p *userListProvider) Users(context.Context) ([]providers.User, error)       { return p.users, nil }

func collect(sub *events.Subscription) []events.Event {
	var out []events.Event
	for {
		select {
		case e := <-sub.C:
			out = append(out, e)
		default:
			return out
		}
	}
}

// The first inventory sync of a server sets a baseline and announces
// nothing; later syncs and playback announce accounts and devices seen for
// the first time, once.
func TestDiscoveryBaseline(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.W.Exec(`INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('s','jellyfin','http://h',x'00',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := res.LastInsertId()
	hub := events.NewHub()
	sub := hub.Subscribe(64, nil)
	defer sub.Close()
	st := NewStore(db)
	st.hub = hub
	caps := providers.Capabilities{providers.CapUsers: {Support: providers.SupportNative}}
	prov := &userListProvider{users: []providers.User{{ID: "a", Name: "alice"}, {ID: "b", Name: "bob"}}}

	// Playback before any baseline: stored, not announced.
	p := sess("s1", "i1", 0, providers.StatePlaying)
	p.UserID, p.DeviceID = "early", "dev-early"
	m := NewMachine(sid, DefaultConfig())
	if err := st.Apply(ctx, sid, m.Observe(t0, []providers.Session{p})); err != nil {
		t.Fatal(err)
	}
	if err := st.SyncInventory(ctx, sid, prov, caps); err != nil {
		t.Fatal(err)
	}
	if evs := collect(sub); len(evs) != 0 {
		t.Fatalf("baseline announced %d events", len(evs))
	}

	prov.users = append(prov.users, providers.User{ID: "c", Name: "carol"})
	if err := st.SyncInventory(ctx, sid, prov, caps); err != nil {
		t.Fatal(err)
	}
	evs := collect(sub)
	if len(evs) != 1 || evs[0].Topic != events.TopicUserNew || evs[0].Data.(NewUser).UserName != "carol" || evs[0].Data.(NewUser).Source != "inventory" {
		t.Fatalf("second sync: %+v", evs)
	}
	if err := st.SyncInventory(ctx, sid, prov, caps); err != nil {
		t.Fatal(err)
	}
	if evs := collect(sub); len(evs) != 0 {
		t.Fatalf("repeat sync announced %d events", len(evs))
	}

	// After the baseline, playback announces a new user and a new device,
	// a known user on a new device only the device.
	p2 := sess("s2", "i2", 0, providers.StatePlaying)
	p2.UserID, p2.UserName, p2.DeviceID, p2.DeviceName = "d", "dave", "dev-d", "Phone"
	p3 := sess("s3", "i3", 0, providers.StatePlaying)
	p3.UserID, p3.DeviceID = "a", "dev-a"
	if err := st.Apply(ctx, sid, m.Observe(at(10), []providers.Session{p, p2, p3})); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, e := range collect(sub) {
		switch d := e.Data.(type) {
		case NewUser:
			got["user:"+d.UserName+":"+d.Source]++
		case NewDevice:
			got["device:"+d.DeviceID]++
		}
	}
	want := map[string]int{"user:dave:playback": 1, "device:dev-d": 1, "device:dev-a": 1}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("got %v", got)
		}
	}
}
