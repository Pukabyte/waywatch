package auth

import (
	"context"
	"errors"
	"testing"
)

func TestRecoverAccount(t *testing.T) {
	s, db := newSvc(t)
	s.LockAfter = 3
	ctx := context.Background()
	if _, err := s.CreateFirstAdmin(ctx, "admin", "a-long-password"); err != nil {
		t.Fatal(err)
	}
	tok, _, err := s.Login(ctx, "admin", "a-long-password", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// Lock the account, mark it disabled and pretend two-factor is on.
	for i := 0; i < 3; i++ {
		s.Login(ctx, "admin", "wrong-password", "", "")
	}
	if _, err := db.W.Exec(`UPDATE accounts SET disabled=1, totp_enabled=1 WHERE username='admin'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO recovery_codes(account_id,code_hash) SELECT id,'x' FROM accounts WHERE username='admin'`); err != nil {
		t.Fatal(err)
	}

	if _, err := s.RecoverAccount(ctx, "nobody", false); !errors.Is(err, ErrNoSuchAccount) {
		t.Fatalf("unknown account: %v", err)
	}

	pw, err := s.RecoverAccount(ctx, "ADMIN", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(pw) != 24 {
		t.Fatalf("password length %d", len(pw))
	}
	// Existing sessions are gone; the old password no longer works.
	if _, err := s.SessionPrincipal(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatal("session survived recovery")
	}
	if _, _, err := s.Login(ctx, "admin", "a-long-password", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: %v", err)
	}
	// The new password signs in directly: no lockout, not disabled, no second factor.
	_, p, err := s.Login(ctx, "admin", pw, "", "")
	if err != nil {
		t.Fatalf("sign in with the new password: %v", err)
	}
	if p.MFAPending {
		t.Fatal("two-factor still required")
	}
	var codes, audits int
	db.R.QueryRow(`SELECT COUNT(*) FROM recovery_codes`).Scan(&codes)
	db.R.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='account.recovered' AND target='ADMIN' AND details NOT LIKE '%` + pw + `%'`).Scan(&audits)
	if codes != 0 || audits != 1 {
		t.Fatalf("recovery codes %d, audit entries %d", codes, audits)
	}

	// Without the flag, two-factor is left alone.
	db.W.Exec(`UPDATE accounts SET totp_enabled=1 WHERE username='admin'`)
	pw2, err := s.RecoverAccount(ctx, "admin", false)
	if err != nil || pw2 == pw {
		t.Fatalf("second recovery: %v", err)
	}
	var totp int
	db.R.QueryRow(`SELECT totp_enabled FROM accounts WHERE username='admin'`).Scan(&totp)
	if totp != 1 {
		t.Fatal("two-factor removed without being asked")
	}
}
