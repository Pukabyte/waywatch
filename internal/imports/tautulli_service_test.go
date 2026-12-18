package imports

import (
	"errors"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// The Tautulli wizard: the only Plex server is suggested, non-Plex targets are
// refused, users are suggested (by Plex account id or name) but never linked
// without a decision, duplicates are detected, and rollback removes exactly
// the import's plays.
func TestTautulliImportFlow(t *testing.T) {
	e := newTestEnv(t)
	plexID, err := e.st.Create(e.ctx, servers.Input{Name: "Den Plex", Provider: providers.KindPlex, URL: "http://192.0.2.7:32400", APIKey: "token"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	viewer := e.mediaUser(plexID, "8008135", "viewer-one")
	ownerByName := e.mediaUser(plexID, "1", "owner") // the owner's local id differs from Tautulli's

	imp := e.upload(KindTautulli, "tautulli_history.synthesized.json")
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusReady)
	if imp.Summary.Staged != 4 || imp.ErrorCount != 1 {
		t.Fatalf("summary %+v errors %v", imp.Summary, imp.Errors)
	}
	p, err := e.svc.Preview(e.ctx, imp.ID, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Servers) != 1 || p.Servers[0].SuggestedID == nil || *p.Servers[0].SuggestedID != plexID || p.Servers[0].SuggestedBy != "only_plex_server" {
		t.Fatalf("servers %+v", p.Servers)
	}
	if !p.CanCreateUsers {
		t.Error("Tautulli user ids are Plex account ids; creating users should be allowed")
	}
	byKey := map[string]PreviewUser{}
	for _, u := range p.Users {
		byKey[u.UserKey] = u
		if u.Decision != nil {
			t.Errorf("%s decided without confirmation", u.UserKey)
		}
	}
	if c := byKey["id:8008135"].Candidates; len(c) != 1 || c[0].Match != "id" || c[0].MediaUserID != viewer {
		t.Errorf("viewer candidates %+v", c)
	}
	if c := byKey["id:1000001"].Candidates; len(c) != 1 || c[0].Match != "name" || c[0].MediaUserID != ownerByName {
		t.Errorf("owner candidates %+v (name match only)", c)
	}

	// A Jellyfin target is refused.
	var ie *InputError
	if err := e.svc.SetMapping(e.ctx, imp.ID, Mapping{Servers: []ServerDecision{{ServerKey: tautulliServerKey, TargetServerID: ptr(1)}}, DefaultUserAction: ActionUnlinked}, allowAll); !errors.As(err, &ie) {
		t.Fatalf("jellyfin target: %v", err)
	}

	// An existing live play of the episode a minute after Tautulli's start.
	if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,watched_ms,play_method,state,outcome,title,item_type,item_remote_id,user_name,media_user_id)
		VALUES(?,?,?,1000,'transcode','ended','completed','The Long Night','episode','4001','viewer-one',?)`, plexID, int64(1765797300+60)*1000, int64(1765797300)*1000, viewer); err != nil {
		t.Fatal(err)
	}
	m := Mapping{
		Servers:                []ServerDecision{{ServerKey: tautulliServerKey, TargetServerID: ptr(plexID)}},
		Users:                  []UserDecision{{ServerKey: tautulliServerKey, UserKey: "id:8008135", Action: ActionMap, MediaUserID: ptr(viewer)}},
		DefaultUserAction:      ActionUnlinked,
		DuplicateWindowMinutes: 5, SkipProbableDuplicates: true,
	}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	if d, err := e.svc.Duplicates(e.ctx, imp.ID); err != nil || d.Probable != 1 || d.Checked != 4 {
		t.Fatalf("duplicates %+v %v", d, err)
	}
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusCommitted)
	if r := imp.Summary.Result; r == nil || r.Imported != 3 || r.ProbableDuplicates != 1 {
		t.Fatalf("result %+v", imp.Summary.Result)
	}
	var src string
	var mu *int64
	var watched, paused int64
	var outcome string
	if err := e.db.R.QueryRow(`SELECT source,media_user_id,watched_ms,paused_ms,outcome FROM plays WHERE import_key='tautulli:1090'`).Scan(&src, &mu, &watched, &paused, &outcome); err != nil {
		t.Fatal(err)
	}
	if src != "import:tautulli" || mu == nil || *mu != viewer || watched != 240_000 || outcome != "completed" {
		t.Errorf("track play: src=%s mu=%v watched=%d outcome=%s", src, mu, watched, outcome)
	}
	var ownerMU *int64
	if err := e.db.R.QueryRow(`SELECT media_user_id FROM plays WHERE import_key='tautulli:1101'`).Scan(&ownerMU); err != nil || ownerMU != nil {
		t.Errorf("owner must stay unlinked without a decision: %v %v", ownerMU, err)
	}
	if err := e.svc.Rollback(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusRolledBack)
	if n := e.count(`SELECT COUNT(*) FROM plays`); n != 1 {
		t.Errorf("%d plays after rollback, want the live one", n)
	}
}
