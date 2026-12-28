package plex

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// plexTVURL is Plex's account service. A Plex server does not know the email
// addresses of its users; plex.tv does.
const plexTVURL = "https://plex.tv"

// ownerAccountID is the id a Plex server uses for its owner, whatever the
// owner's plex.tv id is.
const ownerAccountID = "1"

// newPlexTV returns a client for plex.tv. It never uses the server's own
// HTTP client: that one may skip certificate checks or trust an extra CA,
// and the owner's token must not travel over such a connection.
func newPlexTV(auth func(*http.Request), userAgent string) (*httpx.Client, error) {
	hc, err := security.NewHTTPClient(security.ClientOptions{})
	if err != nil {
		return nil, err
	}
	return &httpx.Client{HTTP: hc, BaseURL: plexTVURL, UserAgent: userAgent, Auth: auth}, nil
}

// UserEmails implements providers.UserEmailer with the two plex.tv documents
// Tautulli uses (plexpy/plextv.py): GET /api/users lists the people the
// owner shares with, whose ids are the account ids the server reports, and
// GET /users/account is the owner. Neither is officially documented. Managed
// home users have no address.
func (p *Provider) UserEmails(ctx context.Context) (map[string]string, error) {
	var friends struct {
		Users []struct {
			ID    string `xml:"id,attr"`
			Email string `xml:"email,attr"`
		} `xml:"User"`
	}
	if err := p.plexTVGet(ctx, "/api/users", "MediaContainer", &friends); err != nil {
		return nil, err
	}
	var owner struct {
		Email string `xml:"email,attr"`
	}
	if err := p.plexTVGet(ctx, "/users/account", "user", &owner); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(friends.Users)+1)
	for _, u := range friends.Users {
		if u.ID != "" && u.Email != "" {
			out[u.ID] = u.Email
		}
	}
	if owner.Email != "" {
		out[ownerAccountID] = owner.Email
	}
	return out, nil
}

// plexTVGet decodes the XML document at path, whose root must be named root.
func (p *Provider) plexTVGet(ctx context.Context, path, root string, out any) error {
	resp, err := p.tv.Raw(ctx, path, nil)
	if err != nil {
		var pe *providers.Error
		if errors.As(err, &pe) && (pe.StatusCode == http.StatusUnauthorized || pe.StatusCode == http.StatusForbidden) {
			cp := *pe
			cp.Hint = "plex.tv refused this token. It must belong to the server owner's Plex account."
			return &cp
		}
		return err
	}
	defer resp.Body.Close()
	bad := func(err error) error {
		return &providers.Error{Kind: providers.ErrProtocol, Op: "GET plex.tv" + path, Err: err}
	}
	dec := xml.NewDecoder(io.LimitReader(resp.Body, httpx.MaxBody))
	for {
		tok, err := dec.Token()
		if err != nil {
			return bad(err)
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if el.Name.Local != root {
			return bad(fmt.Errorf("unexpected element %q", el.Name.Local))
		}
		if err := dec.DecodeElement(out, &el); err != nil {
			return bad(err)
		}
		return nil
	}
}
