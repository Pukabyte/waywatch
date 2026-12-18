package providers

import (
	"context"
	"testing"
)

type bareProvider struct{}

func (bareProvider) Kind() Kind                                               { return KindJellyfin }
func (bareProvider) Info(context.Context) (ServerInfo, error)                 { return ServerInfo{}, nil }
func (bareProvider) DetectCapabilities(context.Context) (Capabilities, error) { return nil, nil }
func (bareProvider) Sessions(context.Context) ([]Session, error)              { return nil, nil }

type managingProvider struct{ bareProvider }

func (managingProvider) SetUserDisabled(context.Context, string, bool) error { return nil }

// User management is offered only when the adapter can do it; the server's
// own support is kept in the note otherwise.
func TestEffectiveUserManagement(t *testing.T) {
	caps := Capabilities{CapUserManagement: {Support: SupportNative, Note: "Admins excluded."}}
	if got := Effective(managingProvider{}, caps)[CapUserManagement]; got.Support != SupportNative || got.Note != "Admins excluded." {
		t.Fatalf("adapter with UserManager: %+v", got)
	}
	got := Effective(bareProvider{}, caps)[CapUserManagement]
	if got.Support != SupportUnavailable || got.Note == "" {
		t.Fatalf("adapter without UserManager: %+v", got)
	}
	off := Capabilities{CapUserManagement: {Support: SupportUnavailable, Note: "No endpoint."}}
	if got := Effective(managingProvider{}, off)[CapUserManagement]; got.Support != SupportUnavailable || got.Note != "No endpoint." {
		t.Fatalf("server without support: %+v", got)
	}
}
