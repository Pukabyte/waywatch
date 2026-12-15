package security

import (
	"testing"
	"time"
)

// RFC 6238 Appendix B test vector (SHA-1, secret "12345678901234567890").
func TestTOTPRFCVector(t *testing.T) {
	key := []byte("12345678901234567890")
	if got := totpCode(key, 59/30); got != "287082" {
		t.Fatalf("got %s", got)
	}
	if got := totpCode(key, 1111111109/30); got != "081804" {
		t.Fatalf("got %s", got)
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret := NewTOTPSecret()
	key, _ := b32.DecodeString(secret)
	now := time.Unix(1_800_000_000, 0)
	code := totpCode(key, now.Unix()/30)
	step, ok := VerifyTOTP(secret, code, now, 0)
	if !ok {
		t.Fatal("valid code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(90*time.Second), 0); ok {
		t.Fatal("code accepted three steps later")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Fatal("short code accepted")
	}
}
