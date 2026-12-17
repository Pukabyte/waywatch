package security

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime/debug"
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
	key := argonKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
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
	got := argonKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// argonKey runs Argon2id and then returns its work area (argonMemory KiB) to
// the operating system. Sign-ins are rare, and without this the garbage stays
// in the process's resident memory until the next garbage collection, which
// in a mostly idle process can be minutes away (docs/performance.md).
func argonKey(pw, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	key := argon2.IDKey(pw, salt, t, m, p, n)
	debug.FreeOSMemory()
	return key
}

// dummyHash is verified against when a username does not exist, so that
// response timing does not reveal which usernames are valid. It has the same
// parameters as a real hash, so verifying against it costs the same, but its
// key is random bytes rather than the output of Argon2: no password matches
// it, and building it at startup does not run a 64 MiB hash that would
// otherwise stay in the idle process's memory (docs/performance.md).
var dummyHash = func() string {
	salt := make([]byte, argonSaltLen)
	key := make([]byte, argonKeyLen)
	if _, err := rand.Read(salt); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}()

// BurnPasswordCheck spends the same time as a real verification.
func BurnPasswordCheck(ctx context.Context, pw string) { _, _ = VerifyPassword(ctx, pw, dummyHash) }
