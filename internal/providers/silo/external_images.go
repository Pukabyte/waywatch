package silo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Only these observed artwork services are eligible. The injected transport
// independently rejects private/loopback/link-local addresses at dial time,
// including DNS answers that change between lookups. No ambient proxy is used.
func allowedArtworkURL(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	if u.Host != u.Hostname() && u.Host != u.Hostname()+":443" {
		return false
	}
	switch u.Hostname() {
	case "image.tmdb.org", "img.mediux.io", "artworks.thetvdb.com":
		return true
	}
	return false
}

func externalArtworkError() error {
	// Do not attach the original error: net/http errors can contain signed URLs.
	return &providers.Error{Kind: providers.ErrProtocol, Op: "image", Err: errors.New("external artwork request failed")}
}

func (p *Provider) artworkResponse(ctx context.Context, e posterEntry) (*http.Response, error) {
	u, err := url.Parse(e.path)
	if err != nil {
		return nil, externalArtworkError()
	}
	if u.Scheme == "" {
		return p.pub.Raw(ctx, e.path, e.query)
	}
	if !allowedArtworkURL(u) || p.cfg.ExternalHTTP == nil {
		return nil, externalArtworkError()
	}
	client := *p.cfg.ExternalHTTP
	client.Jar = nil
	if client.Timeout <= 0 || client.Timeout > 30*time.Second {
		client.Timeout = 30 * time.Second
	}
	redirect := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !allowedArtworkURL(r.URL) {
			return externalArtworkError()
		}
		if redirect != nil {
			if err := redirect(r, via); err != nil {
				return externalArtworkError()
			}
		}
		// Never copy headers from metadata requests or any previous response.
		r.Header = make(http.Header)
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, externalArtworkError()
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, externalArtworkError()
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || response.ContentLength > maxImageBytes {
		response.Body.Close()
		return nil, externalArtworkError()
	}
	response.Body = &artworkBody{ReadCloser: response.Body}
	return response, nil
}

type artworkBody struct{ io.ReadCloser }

func (b *artworkBody) Read(data []byte) (int, error) {
	n, err := b.ReadCloser.Read(data)
	if err != nil && err != io.EOF {
		return n, externalArtworkError()
	}
	return n, err
}

func (b *artworkBody) Close() error {
	if err := b.ReadCloser.Close(); err != nil {
		return externalArtworkError()
	}
	return nil
}
