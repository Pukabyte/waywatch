package providers

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestCredentialRedactedInSlog(t *testing.T) {
	const secret = "very-secret-key"
	cfg := Config{BaseURL: "http://x", Credential: Credential{APIKey: secret, AdminAPIKey: "separate-administrator-secret"}}
	for _, h := range []func(*bytes.Buffer) slog.Handler{
		func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(h(&buf)).Info("x", "cred", cfg.Credential, "cfg", cfg)
		if strings.Contains(buf.String(), secret) || strings.Contains(buf.String(), "separate-administrator-secret") {
			t.Fatalf("secret logged: %s", buf.String())
		}
	}
}
