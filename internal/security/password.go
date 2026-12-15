package security

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters. 64 MiB / 2 passes keeps a login under ~0.5 s on a
// Raspberry Pi 4 while staying above the OWASP minimums. Hashes record their
// parameters, so these can be raised later without breaking old hashes.
const (
	argonMemory  = 64 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

// hashSlots bounds concurrent hashing so a burst of login attempts cannot
// allocate unbounded memory (each hash uses argonMemory KiB).
var hashSlots = make(chan struct{}, 2)

// ErrPasswordPolicy is returned for passwords that fail the minimum policy.
var ErrPasswordPolicy = errors.New("password must be 10 to 256 characters")

// CheckPasswordPolicy validates a new password.
func CheckPasswordPolicy(pw string) error {
	if n := len([]rune(pw)); n < 10 || len(pw) > 256 {
		return ErrPasswordPolicy
	}
	return nil
}

// HashPassword returns a PHC-formatted Argon2id hash.
func HashPassword(ctx context.Context, pw string) (string, error) {
	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks pw against a PHC Argon2id hash in constant time.
func VerifyPassword(ctx context.Context, pw, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2 version")
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, errors.New("malformed argon2 parameters")
	}
	if m > 1<<20 || t > 16 || p == 0 || p > 16 {
		return false, errors.New("argon2 parameters out of range")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 128 {
		return false, errors.New("malformed argon2 hash")
	}
	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash is verified against when a username does not exist, so that
// response timing does not reveal which usernames are valid.
var dummyHash = func() string {
	h, _ := HashPassword(context.Background(), RandomToken(16))
	return h
}()

// BurnPasswordCheck spends the same time as a real verification.
func BurnPasswordCheck(ctx context.Context, pw string) { _, _ = VerifyPassword(ctx, pw, dummyHash) }
