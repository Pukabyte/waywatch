package people

import (
	"context"
	"errors"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestWHMCSAddress(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for in, want := range map[string]string{
		"":                           "",
		" https://b.example/admin/ ": "https://b.example/admin/clientssummary.php?userid={id}",
		"https://b.example/whmcs/adm/clientssummary.php?userid=5#x": "https://b.example/whmcs/adm/clientssummary.php?userid={id}",
		"https://b.example/index.php?rp=/client/{id}":               "https://b.example/index.php?rp=/client/{id}",
	} {
		if _, err := f.st.SetWHMCSAdminURL(ctx, in); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got, err := f.st.WHMCSClientLink(ctx); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"javascript:alert({id})", "b.example/admin", "https://u:p@b.example/", "https://{id}.example/", "ftp://b.example"} {
		if _, err := f.st.SetWHMCSAdminURL(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
}

type emailProvider struct {
	providers.Provider
	emails map[string]string
	calls  int
}

func (p *emailProvider) UserEmails(context.Context) (map[string]string, error) {
	p.calls++
	return p.emails, nil
}

func TestServerEmails(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.users["alice@1"], f.users["bob@1"]
	remote := func(id int64) (r string) {
		if err := f.db.R.QueryRow(`SELECT remote_id FROM media_users WHERE id=?`, id).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	p := &emailProvider{emails: map[string]string{remote(a): "alice@example.test", remote(b): "not an address"}}
	address := func(id int64) string {
		e, err := f.st.Emails(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(e) == 0 {
			return ""
		}
		return e[0].Address
	}

	// Off by default: the server is not even asked.
	if n, err := f.st.SyncEmails(ctx, 1, p); n != 0 || err != nil || p.calls != 0 {
		t.Fatalf("off: %d %v calls=%d", n, err, p.calls)
	}
	if err := f.st.SetServerEmailsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if n, err := f.st.SyncEmails(ctx, 1, p); n != 1 || err != nil || address(a) != "alice@example.test" || address(b) != "" {
		t.Fatalf("on: %d %v %q %q", n, err, address(a), address(b))
	}

	// A typed address wins over the server's, and survives turning it off.
	if _, err := f.st.SetEmail(ctx, b, "Bob <bob@example.test>"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("display name accepted: %v", err)
	}
	if _, err := f.st.SetEmail(ctx, b, "bob@example.test"); err != nil {
		t.Fatal(err)
	}
	p.emails[remote(b)] = "other@example.test"
	if _, err := f.st.SyncEmails(ctx, 1, p); err != nil || address(b) != "bob@example.test" {
		t.Fatalf("typed address replaced: %q %v", address(b), err)
	}
	// An address the server no longer has is removed.
	delete(p.emails, remote(a))
	if _, err := f.st.SyncEmails(ctx, 1, p); err != nil || address(a) != "" {
		t.Fatalf("stale address kept: %q %v", address(a), err)
	}
	p.emails[remote(a)] = "alice@example.test"
	f.st.SyncEmails(ctx, 1, p)
	if err := f.st.SetServerEmailsEnabled(ctx, false); err != nil || address(a) != "" || address(b) != "bob@example.test" {
		t.Fatalf("after off: %q %q %v", address(a), address(b), err)
	}
}
