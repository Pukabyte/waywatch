package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// Concurrent wrong passwords must all count toward the lockout. Each attempt
// used to read the failure count before the (slow) password check and write
// count+1 afterwards, so parallel attempts overwrote each other and an
// attacker got far more than LockAfter guesses per lockout window.
func TestConcurrentFailuresLockTheAccount(t *testing.T) {
	s, db := newSvc(t)
	ctx := context.Background()
	s.LockAfter = 4
	if _, err := s.CreateFirstAdmin(ctx, "admin", "a-long-password"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range s.LockAfter {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = s.Login(ctx, "admin", "wrong-password", "192.0.2.1", "test")
		}()
	}
	wg.Wait()
	var locked bool
	if err := db.R.QueryRowContext(ctx, `SELECT locked_until IS NOT NULL AND locked_until > ? FROM accounts WHERE username='admin'`,
		int64(0)).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if !locked {
		t.Fatalf("%d concurrent failures did not lock the account", s.LockAfter)
	}
	if _, _, err := s.Login(ctx, "admin", "a-long-password", "192.0.2.1", "test"); !errors.Is(err, ErrLocked) {
		t.Fatalf("login while locked: %v, want ErrLocked", err)
	}
}

// Failed second-factor codes share the same counter.
func TestFailedCodesCountTowardLockout(t *testing.T) {
	s, db := newSvc(t)
	ctx := context.Background()
	s.LockAfter = 3
	id, err := s.CreateFirstAdmin(ctx, "admin", "a-long-password")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s.recordFailure(ctx, id)
	}
	var failed int
	_ = db.R.QueryRowContext(ctx, `SELECT failed_logins FROM accounts WHERE id=?`, id).Scan(&failed)
	if failed != 2 {
		t.Fatalf("failed_logins = %d, want 2", failed)
	}
	s.recordFailure(ctx, id)
	if _, _, err := s.Login(ctx, "admin", "a-long-password", "192.0.2.1", "test"); !errors.Is(err, ErrLocked) {
		t.Fatalf("login after %d failures: %v, want ErrLocked", s.LockAfter, err)
	}
}
