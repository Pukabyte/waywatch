// Package security holds Waywatch's cryptographic and network-safety helpers.
package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SecretBox encrypts small secrets (media server API keys, TOTP seeds) at rest
// with AES-256-GCM. The key lives in a file in the data directory, created
// with 0600 permissions on first start. It can be supplied instead through
// WAYWATCH_SECRET_KEY (base64) so it can be kept outside the data volume.
type SecretBox struct {
	aead cipher.AEAD
}

const keyVersion byte = 1

// LoadOrCreateSecretBox loads the key from env or path, generating it if absent.
func LoadOrCreateSecretBox(path string) (*SecretBox, error) {
	var key []byte
	if v := strings.TrimSpace(os.Getenv("WAYWATCH_SECRET_KEY")); v != "" {
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != 32 {
			return nil, errors.New("WAYWATCH_SECRET_KEY must be 32 bytes, base64 encoded")
		}
		key = k
	} else {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			k, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
			if derr != nil || len(k) != 32 {
				return nil, fmt.Errorf("secret key file %s is corrupt", path)
			}
			key = k
		case errors.Is(err, os.ErrNotExist):
			key = make([]byte, 32)
			if _, err := rand.Read(key); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return nil, err
			}
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil, fmt.Errorf("create secret key: %w", err)
			}
			if _, err := f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
				f.Close()
				return nil, err
			}
			if err := f.Close(); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("read secret key: %w", err)
		}
	}
	return NewSecretBox(key)
}

// NewSecretBox builds a box from a 32-byte key.
func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != 32 {
		return nil, errors.New("secret key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SecretBox{aead: aead}, nil
}

// Seal encrypts plaintext. Output: version byte || nonce || ciphertext.
func (s *SecretBox) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+s.aead.Overhead())
	out = append(out, keyVersion)
	out = append(out, nonce...)
	return s.aead.Seal(out, nonce, plaintext, []byte{keyVersion}), nil
}

// Open decrypts data produced by Seal.
func (s *SecretBox) Open(data []byte) ([]byte, error) {
	ns := s.aead.NonceSize()
	if len(data) < 1+ns+s.aead.Overhead() || data[0] != keyVersion {
		return nil, errors.New("invalid ciphertext")
	}
	pt, err := s.aead.Open(nil, data[1:1+ns], data[1+ns:], []byte{keyVersion})
	if err != nil {
		return nil, errors.New("decrypt failed: wrong secret key or corrupt data")
	}
	return pt, nil
}

// RandomToken returns n random bytes encoded as unpadded base64url.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken returns the hex SHA-256 of a bearer token, for storage and lookup.
func HashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// ConstantTimeEqual compares two strings in constant time.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
