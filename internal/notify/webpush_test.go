package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeB64URL(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return b
}

// RFC 8291 Section 5 and Appendix A.
const (
	rfcPlaintext  = "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24"
	rfcASPublic   = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIg Dll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	rfcASPrivate  = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcUAPublic   = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcx aOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcUAPrivate  = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfcSalt       = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcAuthSecret = "BTBZMqHH6r4Tts7J_aSIgg"
	rfcHeader     = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z 9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml mlMoZIIgDll6e3vCYLocInmYWAmS6Tlz AC8wEqKK6PBru3jl7A8"
	rfcCipher     = "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrd irN6GcG7sFz1y1sqLgVi1VhjVkHsUoEs bI_0LpXMuGvnzQ"
	rfcMessage    = `DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml
	mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT
	pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN`
)

func TestEncryptPushMatchesRFC8291AppendixA(t *testing.T) {
	asKey, err := ecdh.P256().NewPrivateKey(mustB64(t, rfcASPrivate))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(asKey.PublicKey().Bytes(), mustB64(t, rfcASPublic)) {
		t.Fatal("application server public key does not match the RFC")
	}
	plaintext := mustB64(t, rfcPlaintext)
	if string(plaintext) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("plaintext = %q", plaintext)
	}
	got, err := encryptPush(plaintext, mustB64(t, rfcUAPublic), mustB64(t, rfcAuthSecret), asKey, mustB64(t, rfcSalt), 0)
	if err != nil {
		t.Fatal(err)
	}
	header, ct := mustB64(t, rfcHeader), mustB64(t, rfcCipher)
	if len(header) != 86 {
		t.Fatalf("RFC header is %d octets", len(header))
	}
	if !bytes.Equal(got[:86], header) {
		t.Errorf("header\n got %x\nwant %x", got[:86], header)
	}
	if !bytes.Equal(got[86:], ct) {
		t.Errorf("ciphertext\n got %x\nwant %x", got[86:], ct)
	}
	if want := mustB64(t, rfcMessage); !bytes.Equal(got, want) {
		t.Errorf("message does not match RFC 8291 Section 5 (%d vs %d octets)", len(got), len(want))
	}
}

// TestRFC8291IntermediateValues checks the derivation steps one by one, so
// a regression points at the step that broke.
func TestRFC8291IntermediateValues(t *testing.T) {
	asKey, _ := ecdh.P256().NewPrivateKey(mustB64(t, rfcASPrivate))
	uaKey, _ := ecdh.P256().NewPrivateKey(mustB64(t, rfcUAPrivate))
	secret, err := asKey.ECDH(uaKey.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, got []byte, want string) {
		t.Helper()
		if w := mustB64(t, want); !bytes.Equal(got, w) {
			t.Errorf("%s\n got %x\nwant %x", name, got, w)
		}
	}
	check("ecdh_secret", secret, "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs")
	prkKey, _ := hkdf.Extract(sha256.New, secret, mustB64(t, rfcAuthSecret))
	check("PRK_key", prkKey, "Snr3JMxaHVDXHWJn5wdC52WjpCtd2EIEGBykDcZW32k")
	keyInfo := append(append([]byte("WebPush: info\x00"), mustB64(t, rfcUAPublic)...), mustB64(t, rfcASPublic)...)
	check("key_info", keyInfo, `V2ViUHVzaDogaW5mbwAEJXGyvs3942BVG q8e0PTNNmwR zr5VX4m8t7GGpTM5FzFo7OLr4BhZe9MEebhuPI-OztV3
      ylkYfpJGmQ22ggCLDgT-M_SrDepxkU21WCP3O1SUj0Ew bZIHMtu5pZpTKGSCIA5Zent7wmC6HCJ5mFgJkuk5cwAv MBKiiujwa7t45ewP`)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	check("IKM", ikm, "S4lYMb_L0FxCeq0WhDx813KgSYqU26kOyzWUdsXYyrg")
	prk, _ := hkdf.Extract(sha256.New, ikm, mustB64(t, rfcSalt))
	check("PRK", prk, "09_eUZGrsvxChDCGRCdkLiDXrReGOEVeSCdCcPBSJSc")
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	check("CEK", cek, "oIhVW04MRdy2XN9CiKLxTg")
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	check("NONCE", nonce, "4h_95klXJ5E_qnoN")
}

// decryptPush is the user agent side of RFC 8291, used by the tests and the
// fake push service. It checks the header fields and the delimiter.
func decryptPush(body []byte, uaKey *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	if len(body) < pushHeaderLen+pushTagLen {
		return nil, errors.New("short body")
	}
	salt := body[:16]
	rs := binary.BigEndian.Uint32(body[16:20])
	idlen := int(body[20])
	if idlen != 65 {
		return nil, errors.New("keyid is not a 65-octet point")
	}
	asPublic := body[21 : 21+idlen]
	rec := body[21+idlen:]
	if uint32(len(rec)) > rs {
		return nil, errors.New("record larger than rs")
	}
	asKey, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		return nil, err
	}
	secret, err := uaKey.ECDH(asKey)
	if err != nil {
		return nil, err
	}
	keyInfo := append(append([]byte("WebPush: info\x00"), uaKey.PublicKey().Bytes()...), asPublic...)
	ikm, _ := hkdf.Key(sha256.New, secret, authSecret, string(keyInfo), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	pt, err := gcm.Open(nil, nonce, rec, nil)
	if err != nil {
		return nil, err
	}
	pt = bytes.TrimRight(pt, "\x00")
	if len(pt) == 0 || pt[len(pt)-1] != 0x02 {
		return nil, errors.New("missing 0x02 delimiter")
	}
	return pt[:len(pt)-1], nil
}

func TestEncryptPushRoundTripWithPaddingAndLimits(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := bytes.Repeat([]byte{7}, 16)
	msg := []byte(`{"title":"hello"}`)
	body, err := encryptPushRandom(msg, ua.PublicKey().Bytes(), auth, 512)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 86+512+16 {
		t.Errorf("padded body is %d octets, want %d", len(body), 86+512+16)
	}
	got, err := decryptPush(body, ua, auth)
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("round trip = %q, %v", got, err)
	}
	// Two encryptions of the same message never share a key or salt.
	other, _ := encryptPushRandom(msg, ua.PublicKey().Bytes(), auth, 512)
	if bytes.Equal(body[:86], other[:86]) {
		t.Error("salt and server key were reused")
	}
	// The largest permitted plaintext fills a 4096-octet body exactly.
	maxMsg := bytes.Repeat([]byte("a"), pushMaxPlaintext)
	body, err = encryptPushRandom(maxMsg, ua.PublicKey().Bytes(), auth, 0)
	if err != nil || len(body) != 4096 {
		t.Fatalf("max plaintext: %d octets, %v", len(body), err)
	}
	if _, err := encryptPushRandom(append(maxMsg, 'a'), ua.PublicKey().Bytes(), auth, 0); err == nil {
		t.Error("a 3994-octet plaintext was accepted")
	}
	// Invalid keys are refused (RFC 8291 §7: the point must be on the curve).
	bad := ua.PublicKey().Bytes()
	bad[40] ^= 0xff
	if _, err := encryptPushRandom(msg, bad, auth, 0); err == nil {
		t.Error("an off-curve public key was accepted")
	}
	if _, err := encryptPushRandom(msg, ua.PublicKey().Bytes(), auth[:15], 0); err == nil {
		t.Error("a 15-octet auth secret was accepted")
	}
}

// verifyES256 checks a compact JWS with alg ES256 against an uncompressed
// P-256 public key and returns the decoded claims.
func verifyES256(t *testing.T, jwt string, pub []byte) map[string]any {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	var hdr map[string]any
	if err := json.Unmarshal(mustB64(t, parts[0]), &hdr); err != nil || hdr["alg"] != "ES256" || hdr["typ"] != "JWT" {
		t.Fatalf("JWT header = %v, %v", hdr, err)
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		t.Fatal(err)
	}
	sig := mustB64(t, parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature is %d octets, want 64 (R || S)", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("JWT signature does not verify")
	}
	var claims map[string]any
	if err := json.Unmarshal(mustB64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

// TestVerifierAcceptsRFC8292Example proves the verifier used below is a
// correct ES256 check: it accepts the signed example of RFC 8292 §2.4.
func TestVerifierAcceptsRFC8292Example(t *testing.T) {
	jwt := strings.Join(strings.Fields(`eyJ0eXAiOiJKV1QiLCJhbGciOiJFUzI1NiJ9.eyJhdWQiOiJodHRwczovL3
        B1c2guZXhhbXBsZS5uZXQiLCJleHAiOjE0NTM1MjM3NjgsInN1YiI6Im1ha
        Wx0bzpwdXNoQGV4YW1wbGUuY29tIn0.i3CYb7t4xfxCDquptFOepC9GAu_H
        LGkMlMuCGSK2rpiUfnK9ojFwDXb1JrErtmysazNjjvW2L9OkSSHzvoD1oA`), "")
	k := mustB64(t, "BA1Hxzyi1RUM1b5wjxsn7nGxAszw2u61m164i3MrAIxHF6YK5h4SDYic-dRuU_RCPCfA5aq9ojSwk5Y2EmClBPs")
	claims := verifyES256(t, jwt, k)
	if claims["aud"] != "https://push.example.net" || claims["sub"] != "mailto:push@example.com" || claims["exp"] != float64(1453523768) {
		t.Errorf("claims = %v", claims)
	}
}

func TestVAPIDAuthorization(t *testing.T) {
	keys, err := newVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys.pub) != 65 || keys.pub[0] != 0x04 {
		t.Fatalf("public key is not an uncompressed point: %x", keys.pub)
	}
	raw, _ := keys.priv.Bytes()
	again, err := vapidFromRaw(raw)
	if err != nil || !bytes.Equal(again.pub, keys.pub) {
		t.Fatal("raw private key does not round-trip")
	}
	now := time.Unix(1_800_000_000, 0)
	u, _ := url.Parse("https://Push.Example.net:443/p/abc?x=1")
	h, err := keys.authorization(u, "mailto:admin@example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "vapid t=") || !strings.HasSuffix(h, ", k="+keys.publicKey()) {
		t.Fatalf("Authorization = %q", h)
	}
	tok := strings.TrimSuffix(strings.TrimPrefix(h, "vapid t="), ", k="+keys.publicKey())
	claims := verifyES256(t, tok, keys.pub)
	if claims["aud"] != "https://push.example.net" {
		t.Errorf("aud = %v (must be the origin, without the default port, path or query)", claims["aud"])
	}
	if exp := int64(claims["exp"].(float64)); exp <= now.Unix() || exp > now.Add(24*time.Hour).Unix() {
		t.Errorf("exp %d is not within 24 h of now (RFC 8292 §2)", exp)
	}
	if claims["sub"] != "mailto:admin@example.com" {
		t.Errorf("sub = %v", claims["sub"])
	}
	// A different signing key must not verify (the check is real).
	other, _ := newVAPIDKeys()
	key, _ := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), other.pub)
	parts := strings.Split(tok, ".")
	sig := mustB64(t, parts[2])
	d := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if ecdsa.Verify(key, d[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("signature verified with an unrelated key")
	}
	for in, want := range map[string]string{
		"https://fcm.googleapis.com/fcm/send/x":      "https://fcm.googleapis.com",
		"https://updates.push.services.mozilla.com/": "https://updates.push.services.mozilla.com",
		"https://web.push.apple.com:8443/3/abc":      "https://web.push.apple.com:8443",
	} {
		u, _ := url.Parse(in)
		if got := pushOrigin(u); got != want {
			t.Errorf("pushOrigin(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestValidateVAPIDSubject(t *testing.T) {
	for _, ok := range []string{"mailto:admin@example.com", "https://example.com/contact", " mailto:a@b.c "} {
		if err := validateVAPIDSubject(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "admin@example.com", "http://example.com", "mailto:", "mailto:nobody", "mailto:a@b.c,c@d.e", "https://", "ftp://x", strings.Repeat("a", 300)} {
		if err := validateVAPIDSubject(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
