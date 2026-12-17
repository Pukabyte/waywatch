package notify

// Web Push message encryption and application server identification,
// implemented with the Go standard library:
//
//   - RFC 8291 (Message Encryption for Web Push) using the "aes128gcm"
//     content coding of RFC 8188, with a single record;
//   - RFC 8292 (VAPID): an ES256-signed JWT in an "Authorization: vapid"
//     header, plus the signing public key.
//
// The push service only ever sees the encrypted record; the browser that
// created the subscription holds the only private key able to decrypt it.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Sizes fixed by RFC 8291 and RFC 8188.
const (
	pushAuthSecretLen = 16 // RFC 8291 §3.2
	pushSaltLen       = 16 // RFC 8188 §2.1
	pushKeyLen        = 65 // uncompressed P-256 point (X9.62)
	pushRecordSize    = 4096
	pushHeaderLen     = pushSaltLen + 4 + 1 + pushKeyLen // 86 octets
	pushTagLen        = 16
	// pushMaxPlaintext is the largest plaintext that fits a 4096-octet push
	// message body with the minimum padding (the delimiter): RFC 8291 §4.
	pushMaxPlaintext = pushRecordSize - pushHeaderLen - 1 - pushTagLen // 3993
	// vapidTokenTTL is the JWT lifetime; RFC 8292 §2 allows at most 24 h.
	vapidTokenTTL = 12 * time.Hour
)

// b64 is base64url without padding, as used by the Push API, JWS and the
// RFC examples.
var b64 = base64.RawURLEncoding

// decodeB64URL accepts base64url with or without padding (browsers omit it,
// some libraries add it).
func decodeB64URL(s string) ([]byte, error) {
	return b64.DecodeString(strings.TrimRight(strings.TrimSpace(s), "="))
}

// encryptPush encrypts plaintext for one subscription (RFC 8291 §3.4) and
// returns the complete aes128gcm body: the 86-octet header followed by one
// record. asKey is the application server's ECDH key pair, which must be
// fresh for every message; salt must be 16 random octets. padTo, when
// larger than the plaintext, adds zero padding after the delimiter so the
// push service cannot learn the exact length (RFC 8291 §7).
func encryptPush(plaintext, uaPublic, authSecret []byte, asKey *ecdh.PrivateKey, salt []byte, padTo int) ([]byte, error) {
	if len(authSecret) != pushAuthSecretLen {
		return nil, fmt.Errorf("auth secret must be %d octets", pushAuthSecretLen)
	}
	if len(salt) != pushSaltLen {
		return nil, fmt.Errorf("salt must be %d octets", pushSaltLen)
	}
	if len(plaintext) > pushMaxPlaintext {
		return nil, fmt.Errorf("payload of %d octets exceeds the %d-octet limit", len(plaintext), pushMaxPlaintext)
	}
	// NewPublicKey checks that the point is on the P-256 curve and not the
	// point at infinity, as RFC 8291 §7 requires.
	uaKey, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, errors.New("the browser's public key is not a valid P-256 point")
	}
	asPublic := asKey.PublicKey().Bytes()
	ecdhSecret, err := asKey.ECDH(uaKey)
	if err != nil {
		return nil, err
	}

	// IKM = HKDF(salt=auth_secret, IKM=ecdh_secret, info=key_info, L=32)
	keyInfo := make([]byte, 0, 14+2*pushKeyLen)
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPublic...)
	keyInfo = append(keyInfo, asPublic...)
	ikm, err := hkdf.Key(sha256.New, ecdhSecret, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	// RFC 8188 §2.2 and §2.3: PRK = HKDF-Extract(salt, IKM), then the
	// content encryption key and the nonce.
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}

	// A single, last record: plaintext, the 0x02 delimiter, zero padding.
	// The nonce is used as is: the sequence number of the only record is 0.
	recLen := len(plaintext) + 1
	if padTo > recLen {
		recLen = padTo
	}
	if recLen+pushTagLen > pushRecordSize-pushHeaderLen {
		recLen = pushRecordSize - pushHeaderLen - pushTagLen
	}
	record := make([]byte, recLen)
	copy(record, plaintext)
	record[len(plaintext)] = 0x02

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, pushHeaderLen+recLen+pushTagLen)
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, pushRecordSize) // rs > record + tag (RFC 8291 §4)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return gcm.Seal(out, nonce, record, nil), nil
}

// encryptPushRandom encrypts with a fresh application server key pair and
// a random salt, as every real message must.
func encryptPushRandom(plaintext, uaPublic, authSecret []byte, padTo int) ([]byte, error) {
	asKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, pushSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encryptPush(plaintext, uaPublic, authSecret, asKey, salt, padTo)
}

// ---------------------------------------------------------------- VAPID

// vapidKeys is the application server's signing key pair (RFC 8292 §2).
// Browsers bind every subscription to its public key.
type vapidKeys struct {
	priv *ecdsa.PrivateKey
	pub  []byte // uncompressed point, 65 octets
}

func newVAPIDKeys() (*vapidKeys, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return vapidFromPrivate(k)
}

func vapidFromPrivate(k *ecdsa.PrivateKey) (*vapidKeys, error) {
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &vapidKeys{priv: k, pub: pub}, nil
}

// vapidFromRaw parses a raw 32-octet P-256 private scalar.
func vapidFromRaw(d []byte) (*vapidKeys, error) {
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		return nil, err
	}
	return vapidFromPrivate(k)
}

// publicKey returns the base64url public key, the value browsers need as
// applicationServerKey and the "k" parameter of the vapid scheme.
func (v *vapidKeys) publicKey() string { return b64.EncodeToString(v.pub) }

// pushOrigin is the Unicode serialization of the origin of a push resource
// (RFC 6454 §6.1): scheme, host and a non-default port.
func pushOrigin(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && !(u.Scheme == "https" && p == "443") && !(u.Scheme == "http" && p == "80") {
		host += ":" + p
	}
	return strings.ToLower(u.Scheme) + "://" + host
}

// vapidToken signs the JWT of RFC 8292 §2: aud is the push service origin,
// exp at most 24 h ahead, sub the administrator's contact URI.
func (v *vapidKeys) token(aud, sub string, now time.Time) (string, error) {
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub,omitempty"`
	}{aud, now.Add(vapidTokenTTL).Unix(), sub})
	if err != nil {
		return "", err
	}
	input := header + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, v.priv, digest[:])
	if err != nil {
		return "", err
	}
	// JWS ES256 signatures are R || S, each left-padded to 32 octets
	// (RFC 7518 §3.4), not ASN.1.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig), nil
}

// authorization returns the Authorization header value for a push to
// endpoint (RFC 8292 §3).
func (v *vapidKeys) authorization(endpoint *url.URL, sub string, now time.Time) (string, error) {
	t, err := v.token(pushOrigin(endpoint), sub, now)
	if err != nil {
		return "", err
	}
	return "vapid t=" + t + ", k=" + v.publicKey(), nil
}

// validateVAPIDSubject checks the contact URI of RFC 8292 §2.1: a mailto:
// address or an https: URL.
func validateVAPIDSubject(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return errors.New("subject is required: a mailto: address or an https:// URL where the push services can reach you")
	}
	if len(s) > 256 {
		return errors.New("subject: at most 256 characters")
	}
	u, err := url.Parse(s)
	if err != nil {
		return errors.New("subject must be a mailto: address or an https:// URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "mailto":
		addr := u.Opaque
		if at := strings.LastIndex(addr, "@"); at < 1 || at == len(addr)-1 || strings.ContainsAny(addr, " ,<>?") {
			return errors.New("subject: mailto: must be followed by one email address, for example mailto:admin@example.com")
		}
	case "https":
		if u.Hostname() == "" || u.User != nil {
			return errors.New("subject: the https:// URL must include a host and no user name")
		}
	default:
		return errors.New("subject must start with mailto: or https://")
	}
	return nil
}

// ecdhP256Check parses an uncompressed P-256 point, rejecting points that
// are not on the curve (RFC 8291 §7).
func ecdhP256Check(b []byte) (*ecdh.PublicKey, error) { return ecdh.P256().NewPublicKey(b) }
