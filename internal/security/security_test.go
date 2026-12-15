package security

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestSecretBoxRoundTrip(t *testing.T) {
	path := t.TempDir() + "/k"
	b, err := LoadOrCreateSecretBox(path)
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := b.Seal([]byte("api-key-123"))
	b2, err := LoadOrCreateSecretBox(path) // reload same key
	if err != nil {
		t.Fatal(err)
	}
	pt, err := b2.Open(ct)
	if err != nil || string(pt) != "api-key-123" {
		t.Fatalf("pt=%q err=%v", pt, err)
	}
	ct[len(ct)-1] ^= 1
	if _, err := b2.Open(ct); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
}

func TestPassword(t *testing.T) {
	ctx := context.Background()
	h, err := HashPassword(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(ctx, "correct horse battery", h); !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if ok, _ := VerifyPassword(ctx, "wrong", h); ok {
		t.Fatal("wrong password accepted")
	}
	if _, err := VerifyPassword(ctx, "x", "$argon2id$v=19$m=99999999,t=1,p=1$AAAA$AAAA"); err == nil {
		t.Fatal("absurd memory parameter accepted")
	}
	if CheckPasswordPolicy("short") == nil {
		t.Fatal("short password accepted")
	}
}

func TestDestPolicy(t *testing.T) {
	lan := DestPolicy{AllowPrivate: true, AllowLoopback: true}
	public := DestPolicy{}
	cases := []struct {
		ip           string
		lanOK, pubOK bool
	}{
		{"192.168.1.10", true, false},
		{"10.0.0.1", true, false},
		{"100.64.1.1", true, false},
		{"127.0.0.1", true, false},
		{"::1", true, false},
		{"169.254.169.254", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"224.0.0.1", false, false},
		{"::ffff:169.254.169.254", false, false},
		{"8.8.8.8", true, true},
	}
	for _, c := range cases {
		ip := netip.MustParseAddr(c.ip)
		if got := lan.Check(ip) == nil; got != c.lanOK {
			t.Errorf("lan %s: got %v", c.ip, got)
		}
		if got := public.Check(ip) == nil; got != c.pubOK {
			t.Errorf("public %s: got %v", c.ip, got)
		}
	}
}

func TestClientBlocksAtDialTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c, _ := NewHTTPClient(ClientOptions{Policy: DestPolicy{}})
	_, err := c.Get(srv.URL)
	if !errors.Is(err, ErrDestinationBlocked) {
		t.Fatalf("expected blocked loopback, got %v", err)
	}
	c, _ = NewHTTPClient(ClientOptions{Policy: DestPolicy{AllowLoopback: true}})
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestRedirectToOtherHostRefused(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost:"+other.URL[len("http://127.0.0.1:"):], http.StatusFound)
	}))
	defer srv.Close()
	c, _ := NewHTTPClient(ClientOptions{Policy: DestPolicy{AllowLoopback: true}, MaxRedirects: 3})
	if _, err := c.Get(srv.URL); err == nil {
		t.Fatal("cross-host redirect followed")
	}
}

func TestValidateServerURL(t *testing.T) {
	good := map[string]string{
		"http://192.168.1.5:8096/":       "http://192.168.1.5:8096",
		"https://media.example.com/emby": "https://media.example.com/emby",
	}
	for in, want := range good {
		got, err := ValidateServerURL(in)
		if err != nil || got != want {
			t.Errorf("%s: got %q err %v", in, got, err)
		}
	}
	for _, bad := range []string{"ftp://x", "http://user:pw@host", "http://h/?api_key=1", "/relative", "http://"} {
		if _, err := ValidateServerURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
