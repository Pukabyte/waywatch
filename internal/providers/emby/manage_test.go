package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// The policy bodies below follow the UserPolicy schema of the Emby REST API
// reference (docs/research/emby-api.md, "Updating a policy"); they are not
// captured from a live server.

func TestSetUserDisabledEnablesAndSkipsNoOps(t *testing.T) {
	f := newFake(t)
	p := f.provider(t, testKey)
	ctx := context.Background()

	f.json("GET", "/Users/carol", []byte(`{"Id":"carol","Policy":{"IsAdministrator":false,"IsDisabled":true,"EnableRemoteAccess":true}}`))
	f.handle("POST", "/Users/carol/Policy", func(w http.ResponseWriter, r *http.Request) {})
	if err := p.SetUserDisabled(ctx, "carol", false); err != nil {
		t.Fatal(err)
	}
	var posted map[string]any
	if err := json.Unmarshal(f.bodies["POST /emby/Users/carol/Policy"], &posted); err != nil {
		t.Fatal(err)
	}
	if posted["IsDisabled"] != false || posted["EnableRemoteAccess"] != true {
		t.Fatalf("posted policy = %v", posted)
	}

	// Already enabled: nothing is written.
	f.json("GET", "/Users/dave", []byte(`{"Id":"dave","Policy":{"IsAdministrator":false,"IsDisabled":false}}`))
	if err := p.SetUserDisabled(ctx, "dave", false); err != nil {
		t.Fatal(err)
	}
	if f.lastReq("POST", "/Users/dave/Policy") != nil {
		t.Fatal("policy posted for an account already in the requested state")
	}

	// Enabling an administrator is allowed; only disabling is refused.
	f.json("GET", "/Users/admin", []byte(`{"Id":"admin","Policy":{"IsAdministrator":true,"IsDisabled":true}}`))
	f.handle("POST", "/Users/admin/Policy", func(w http.ResponseWriter, r *http.Request) {})
	if err := p.SetUserDisabled(ctx, "admin", false); err != nil {
		t.Fatalf("enabling an administrator: %v", err)
	}

	if err := p.SetUserDisabled(ctx, "", true); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("empty id: %v", err)
	}
}
