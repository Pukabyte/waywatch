package servers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

func TestProviderExternalTransportRejectsPrivateDNSAndIP(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "external.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := security.NewSecretBox(make([]byte, 32))
	store := NewStore(db, box)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer local.Close()
	id, err := store.Create(ctx, Input{Name: "Silo", Provider: providers.KindSilo, URL: local.URL, APIKey: "synthetic"}, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	_, cfg, err := store.ProviderConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	response, err := cfg.HTTP.Get(local.URL)
	if err != nil {
		t.Fatal("server LAN transport unavailable", err)
	}
	response.Body.Close()
	for _, target := range []string{local.URL, strings.Replace(local.URL, "127.0.0.1", "localhost", 1), "http://169.254.169.254/"} {
		if response, err := cfg.ExternalHTTP.Get(target); !errors.Is(err, security.ErrDestinationBlocked) {
			if response != nil {
				response.Body.Close()
			}
			t.Fatalf("public transport failed to block private target: %v", err)
		}
	}
}
