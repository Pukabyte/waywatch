package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestProviderFailureCarriesTheHint(t *testing.T) {
	err := &providers.Error{Kind: providers.ErrUnauthorized, Op: "POST /x", StatusCode: 403, Err: errors.New("unauthorized"),
		Hint: "This Silo API key is not allowed to use this endpoint. Stop and message require the admin:sessions:control scope."}
	e := providerFailure(err)
	if e.Status != 502 || e.Hint != err.Hint {
		t.Fatalf("got %+v", e)
	}
	if plain := providerFailure(errors.New("boom")); plain.Hint != "" {
		t.Fatalf("hint = %q", plain.Hint)
	}
}

func TestProviderFailureExplainsCommonStatuses(t *testing.T) {
	for status, want := range map[int]string{403: "administrator key", 401: "administrator key", 404: "already ended", 500: ""} {
		e := providerFailure(&providers.Error{Kind: providers.ErrProtocol, Op: "POST /x", StatusCode: status, Err: errors.New("x")})
		if want == "" && e.Hint != "" || want != "" && !strings.Contains(e.Hint, want) {
			t.Fatalf("status %d: hint %q", status, e.Hint)
		}
	}
}
