package servers

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"path/filepath"
	"testing"
)

func TestDualCredentialsMergeAndClear(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "waywatch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := security.NewSecretBox(make([]byte, 32))
	store := NewStore(db, box)
	admin := "administrator"
	input := Input{Name: "Silo", Provider: providers.KindSilo, URL: "http://127.0.0.1:8080", APIKey: "monitoring", AdminAPIKey: &admin}
	id, err := store.Create(ctx, input, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(primary, secondary string) {
		t.Helper()
		_, cfg, err := store.ProviderConfig(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Credential.APIKey != primary || cfg.Credential.AdminAPIKey != secondary {
			t.Fatal("stored credentials did not match expected merged values")
		}
	}
	check("monitoring", admin)
	var encrypted []byte
	if err := db.R.QueryRowContext(ctx, "SELECT credential_enc FROM servers WHERE id=?", id).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte(admin)) || bytes.Contains(encrypted, []byte("monitoring")) {
		t.Fatal("credentials were stored in plaintext")
	}
	server, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	response, err := json.Marshal(server)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(response, []byte(admin)) || bytes.Contains(response, []byte("monitoring")) {
		t.Fatal("server response exposed a credential")
	}

	input.APIKey = ""
	input.AdminAPIKey = nil
	input.Name = "Renamed"
	if err := store.Update(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	check("monitoring", admin)
	input.APIKey = "rotated"
	if err := store.Update(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	check("rotated", admin)
	input.APIKey = ""
	empty := ""
	input.AdminAPIKey = &empty
	if err := store.Update(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	check("rotated", "")
	input.AdminAPIKey = &admin
	if err := store.Update(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	check("rotated", admin)
}

func TestAdministratorKeyValidation(t *testing.T) {
	for _, key := range []string{"bad\r\nheader", string(make([]byte, 513)), "administrator"} {
		input := Input{Name: "Emby", Provider: providers.KindEmby, URL: "http://127.0.0.1:8096", APIKey: "primary", AdminAPIKey: &key}
		if err := input.Validate(true); err == nil {
			t.Fatal("invalid secondary credential accepted")
		}
	}
}
