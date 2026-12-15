package auth

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

func newSvc(t *testing.T) (*Service, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	return NewService(db, box), db
}

func TestFirstAdminOnlyOnce(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.CreateFirstAdmin(ctx, "admin", "a-long-password")
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, e := range errs {
		if e == nil {
			ok++
		} else if !errors.Is(e, ErrSetupDone) {
			t.Fatalf("unexpected error %v", e)
		}
	}
	if ok != 1 {
		t.Fatalf("%d admins created", ok)
	}
	if req, _ := s.SetupRequired(ctx); req {
		t.Fatal("setup still required")
	}
}

func TestLoginSessionLogoutAndLockout(t *testing.T) {
	s, _ := newSvc(t)
	s.LockAfter = 3
	ctx := context.Background()
	if _, err := s.CreateFirstAdmin(ctx, "admin", "a-long-password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "nobody", "x", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	tok, p, err := s.Login(ctx, "ADMIN", "a-long-password", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Can(PermServersManage) || p.CSRFToken == "" {
		t.Fatal("admin lacks permissions or csrf")
	}
	p2, err := s.SessionPrincipal(ctx, tok)
	if err != nil || p2.Username != "admin" {
		t.Fatalf("session lookup: %v", err)
	}
	if err := s.Logout(ctx, p2.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionPrincipal(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatal("session survived logout")
	}
	for i := 0; i < 3; i++ {
		s.Login(ctx, "admin", "wrong-password", "", "")
	}
	if _, _, err := s.Login(ctx, "admin", "a-long-password", "", ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected lockout, got %v", err)
	}
}

func TestTokenScopesIntersectRole(t *testing.T) {
	s, db := newSvc(t)
	ctx := context.Background()
	s.CreateFirstAdmin(ctx, "admin", "a-long-password")
	var viewerRole int64
	db.R.QueryRow(`SELECT id FROM roles WHERE name='viewer'`).Scan(&viewerRole)
	id, err := s.CreateAccount(ctx, "viewer", "another-long-pw", viewerRole, []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	vp, _ := s.principalForAccount(ctx, id)
	if vp.Can(PermServersManage) || !vp.Can(PermHistoryView) {
		t.Fatal("viewer permissions wrong")
	}
	if vp.CanServer(1) || !vp.CanServer(2) {
		t.Fatal("server scope wrong")
	}
	if _, err := s.CreateToken(ctx, vp, "x", []Permission{PermServersManage}, 0); err == nil {
		t.Fatal("viewer escalated via token")
	}
	raw, err := s.CreateToken(ctx, vp, "grafana", []Permission{PermHistoryView}, 0)
	if err != nil {
		t.Fatal(err)
	}
	tp, err := s.TokenPrincipal(ctx, raw)
	if err != nil || !tp.Can(PermHistoryView) || tp.Can(PermUsersView) || !tp.ViaToken {
		t.Fatalf("token principal wrong: %+v %v", tp, err)
	}
	// Demote the role: token loses the permission too.
	db.W.Exec(`UPDATE roles SET permissions='["stats.view"]' WHERE name='viewer'`)
	tp, _ = s.TokenPrincipal(ctx, raw)
	if tp.Can(PermHistoryView) {
		t.Fatal("token kept permission removed from role")
	}
	if _, err := s.TokenPrincipal(ctx, "wwt_bogus"); err == nil {
		t.Fatal("bogus token accepted")
	}
}

func TestMFAPendingBlocksPermissions(t *testing.T) {
	p := &Principal{Permissions: []Permission{PermAll}, MFAPending: true}
	if p.Can(PermHistoryView) {
		t.Fatal("MFA-pending principal has permissions")
	}
}

func TestTOTPEnrollAndMFALogin(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	s.CreateFirstAdmin(ctx, "admin", "a-long-password")
	tok, p, _ := s.Login(ctx, "admin", "a-long-password", "", "")
	secret, url, err := s.BeginTOTP(ctx, p)
	if err != nil || url == "" {
		t.Fatal(err)
	}
	if _, err := s.ConfirmTOTP(ctx, p, "000000"); err == nil {
		t.Fatal("wrong code enabled TOTP")
	}
	codes, err := s.ConfirmTOTP(ctx, p, currentCode(secret))
	if err != nil || len(codes) != 10 {
		t.Fatalf("confirm: %v", err)
	}
	_ = tok

	// New login is MFA-pending and has no permissions.
	tok2, p2, err := s.Login(ctx, "admin", "a-long-password", "", "")
	if err != nil || !p2.MFAPending || p2.Can(PermHistoryView) {
		t.Fatalf("pending=%v err=%v", p2.MFAPending, err)
	}
	if _, err := s.CompleteMFA(ctx, tok2, "000000"); err == nil {
		t.Fatal("wrong code passed MFA")
	}
	// Recovery code works once.
	p3, err := s.CompleteMFA(ctx, tok2, codes[0])
	if err != nil || p3.MFAPending || !p3.Can(PermHistoryView) {
		t.Fatalf("recovery: %v", err)
	}
	tok3, _, _ := s.Login(ctx, "admin", "a-long-password", "", "")
	if _, err := s.CompleteMFA(ctx, tok3, codes[0]); err == nil {
		t.Fatal("recovery code reused")
	}
}

func currentCode(secret string) string {
	// Find the code VerifyTOTP accepts for now by brute-forcing is too slow;
	// compute it via the exported verifier's counterpart in security tests.
	return security.TOTPCodeForTest(secret, time.Now())
}
