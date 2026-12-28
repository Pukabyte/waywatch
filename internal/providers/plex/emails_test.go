package plex

import (
	"context"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUserEmails(t *testing.T) {
	prov, err := New(providers.Config{BaseURL: "http://plex.lan:32400", Credential: providers.Credential{APIKey: "tok"},
		HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			t.Errorf("the server's own client was used for %s", r.URL)
			return nil, io.EOF
		})}})
	if err != nil {
		t.Fatal(err)
	}
	p := prov.(*Provider)
	if tr := p.tv.HTTP.Transport.(*http.Transport); tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("plex.tv certificates are not checked")
	}
	status := 200
	p.tv.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "plex.tv" || r.Header.Get("X-Plex-Token") != "tok" || r.URL.RawQuery != "" {
			t.Errorf("request %s", r.URL)
		}
		body := map[string]string{
			"/api/users": `<?xml version="1.0"?><MediaContainer size="2"><User id="501" title="Al" email="al@example.test"><Server id="1"/></User>
				<User id="502" title="Kid" email="" restricted="1"/></MediaContainer>`,
			"/users/account": `<?xml version="1.0"?><user email="owner@example.test" id="77"><subscription active="1"/></user>`,
		}[r.URL.Path]
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	got, err := p.UserEmails(context.Background())
	if err != nil || !maps.Equal(got, map[string]string{"501": "al@example.test", "1": "owner@example.test"}) {
		t.Fatalf("%v %v", got, err)
	}
	status = 401
	if _, err := p.UserEmails(context.Background()); providers.KindOf(err) != providers.ErrUnauthorized || strings.Contains(err.Error(), "tok ") {
		t.Fatalf("refused: %v", err)
	}
}
