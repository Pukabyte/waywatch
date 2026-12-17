package infra

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// An enrollment token is single-use even when many agents present it at
// the same moment: exactly one gets a credential.
func TestEnrollmentTokenIsSingleUseUnderConcurrency(t *testing.T) {
	s, db := newSvc(t)
	ctx := context.Background()
	raw, _, err := s.CreateEnrollment(ctx, 0, EnrollmentInput{Name: "host", Roles: []string{agentproto.RoleMetrics}})
	if err != nil {
		t.Fatal(err)
	}
	const n = 16
	var wg sync.WaitGroup
	results := make([]error, n)
	creds := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, err := s.Enroll(ctx, agentproto.EnrollRequest{Token: raw, Hostname: "h"}, "192.0.2.1")
			results[i], creds[i] = err, resp.Credential
		}(i)
	}
	wg.Wait()
	ok := 0
	for i, err := range results {
		switch {
		case err == nil:
			ok++
			if _, aerr := s.Authenticate(ctx, creds[i]); aerr != nil {
				t.Errorf("issued credential does not authenticate: %v", aerr)
			}
		case !errors.Is(err, ErrTokenInvalid):
			t.Errorf("enroll %d: unexpected error %v", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d agents enrolled with one token, want exactly 1", ok)
	}
	var agents int
	if err := db.R.QueryRow(`SELECT COUNT(*) FROM infra_agents`).Scan(&agents); err != nil {
		t.Fatal(err)
	}
	if agents != 1 {
		t.Fatalf("%d agent rows, want 1 (failed attempts must roll back)", agents)
	}
	// Credentials of other kinds never authenticate an agent.
	for _, c := range []string{raw, "wwt_" + creds[0], "", creds[0] + "x"} {
		if _, err := s.Authenticate(ctx, c); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("Authenticate(%q) = %v, want ErrUnauthorized", c, err)
		}
	}
}
