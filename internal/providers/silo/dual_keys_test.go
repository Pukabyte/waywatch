package silo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestDualCredentialReadRouting(t *testing.T) {
	for _, secondary := range []string{"", "administrator"} {
		t.Run("secondary="+secondary, func(t *testing.T) {
			var got string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{}`))
			}))
			defer server.Close()
			provider, err := New(providers.Config{HTTP: server.Client(), BaseURL: server.URL, Credential: providers.Credential{APIKey: "monitoring", AdminAPIKey: secondary}})
			if err != nil {
				t.Fatal(err)
			}
			p := provider.(*Provider)
			wantRead := "Bearer monitoring"
			if secondary != "" {
				wantRead = "Bearer administrator"
			}
			if _, err := p.Libraries(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got != wantRead {
				t.Fatal("library request used wrong credential")
			}
			if _, err := p.ScheduledTasks(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got != wantRead {
				t.Fatal("task request used wrong credential")
			}
			if _, err := p.ActivityLog(context.Background(), "", 5); err != nil {
				t.Fatal(err)
			}
			if got != wantRead {
				t.Fatal("activity request used wrong credential")
			}

			for _, path := range []string{apiPrefix + "/libraries", apiPrefix + "/admin/tasks", apiPrefix + "/admin/logs/audit", apiPrefix + "/events/capabilities", apiPrefix + "/events/ws-ticket", apiPrefix + "/admin/sessions", apiPrefix + "/admin/tasks/1"} {
				want := "Bearer monitoring"
				if secondary != "" && (path == apiPrefix+"/libraries" || path == apiPrefix+"/admin/tasks" || path == apiPrefix+"/admin/logs/audit") {
					want = "Bearer administrator"
				}
				if _, err := p.probe(context.Background(), path, nil, nil); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s: got %q, want %q", path, got, want)
				}
			}
		})
	}
}
