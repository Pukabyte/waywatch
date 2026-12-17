package security

import (
	"context"
	"strings"
	"testing"
)

// The dummy hash must cost the same to verify as a real one (same
// parameters, same key length) and must never match a password.
func TestDummyHashMatchesRealHashShape(t *testing.T) {
	ctx := context.Background()
	real, err := HashPassword(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	rp, dp := strings.Split(real, "$"), strings.Split(dummyHash, "$")
	if len(dp) != 6 || dp[1] != rp[1] || dp[2] != rp[2] || dp[3] != rp[3] {
		t.Fatalf("dummy hash %q does not use the parameters of %q", dummyHash, real)
	}
	if len(dp[4]) != len(rp[4]) || len(dp[5]) != len(rp[5]) {
		t.Fatalf("dummy salt/key lengths differ from a real hash")
	}
	for _, pw := range []string{"", "correct horse battery", "password1234"} {
		ok, err := VerifyPassword(ctx, pw, dummyHash)
		if err != nil || ok {
			t.Fatalf("VerifyPassword(%q, dummy) = %v, %v; want false, nil", pw, ok, err)
		}
	}
}
