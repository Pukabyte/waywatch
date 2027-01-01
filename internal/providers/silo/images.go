package silo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Silo serves artwork from signed, expiring, server-relative paths. Image looks
// the path up with the API key and then fetches it without credentials; the
// path is treated as opaque. Posters come from the catalog listing, which a
// monitoring key may read. Backdrops and title logos are only in the item
// detail, which needs a profile of the key's own account and a key with the
// catalog:read scope or an unscoped one (the administrator key when present).

const (
	posterCacheTTL = 30 * time.Minute // signed URLs last about 4 hours
	posterCacheMax = 2048
	maxImageBytes  = 20 << 20
)

// posterEntry is a signed path; an empty path means the item has no such art.
type posterEntry struct {
	path    string
	query   url.Values
	expires time.Time
}

type posterCache struct {
	mu sync.Mutex
	m  map[string]posterEntry
}

func (c *posterCache) get(id string, now time.Time) (posterEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok || !now.Before(e.expires) {
		delete(c.m, id)
		return posterEntry{}, false
	}
	return e, true
}

func (c *posterCache) put(id string, e posterEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= posterCacheMax {
		c.m = map[string]posterEntry{}
	}
	c.m[id] = e
}

func noArtwork() error {
	return &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork of that kind."}
}

// Image implements providers.ImageFetcher for posters, backdrops and logos.
func (p *Provider) Image(ctx context.Context, itemID, kind string, _ int) (io.ReadCloser, string, error) {
	if itemID == "" || (kind != "primary" && kind != "backdrop" && kind != "logo") {
		return nil, "", noArtwork()
	}
	key := kind + ":" + itemID
	for attempt := 0; attempt < 2; attempt++ {
		e, cached := p.posters.get(key, p.now())
		if !cached {
			var err error
			if kind == "primary" {
				if e, err = p.lookupPoster(ctx, itemID); err == nil {
					p.posters.put(key, e)
				}
			} else if err = p.lookupDetailArt(ctx, itemID); err == nil {
				e, _ = p.posters.get(key, p.now())
			}
			if err != nil {
				return nil, "", err
			}
		}
		if e.path == "" {
			return nil, "", noArtwork()
		}
		resp, err := p.artworkResponse(ctx, e)
		if err != nil {
			if cached { // the signature may have expired early: ask again once
				p.posters.mu.Lock()
				delete(p.posters.m, key)
				p.posters.mu.Unlock()
				continue
			}
			return nil, "", err
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "image/") {
			resp.Body.Close()
			return nil, "", &providers.Error{Kind: providers.ErrProtocol, Op: "image", Err: errors.New("response is not an image")}
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, maxImageBytes), resp.Body}, ct, nil
	}
	return nil, "", &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork."}
}

func (p *Provider) lookupPoster(ctx context.Context, id string) (posterEntry, error) {
	q := url.Values{"content_ids": {id}, "limit": {"1"}}
	var col catalogCollection
	if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/catalog/items", q, nil, &col); err != nil {
		return posterEntry{}, forbidden(err, monitorNeed)
	}
	for _, it := range col.Items {
		if it.ContentID != id || it.PosterURL == "" {
			continue
		}
		e, ok := p.signedPath(it.PosterURL)
		if !ok {
			return posterEntry{}, &providers.Error{Kind: providers.ErrProtocol, Op: "image", Err: errors.New("unexpected poster URL")}
		}
		return e, nil
	}
	return posterEntry{}, &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork."}
}

// signedPath accepts signed Silo paths or approved public artwork HTTPS URLs.
func (p *Provider) signedPath(raw string) (posterEntry, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil {
		return posterEntry{}, false
	}
	if allowedArtworkURL(u) {
		return posterEntry{path: u.String(), expires: p.now().Add(posterCacheTTL)}, true
	}
	if u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/api/") {
		return posterEntry{}, false
	}
	return posterEntry{path: u.Path, query: u.Query(), expires: p.now().Add(posterCacheTTL)}, true
}

// lookupDetailArt reads the item's detail once and remembers its backdrop and
// logo, or that it has none.
func (p *Provider) lookupDetailArt(ctx context.Context, id string) error {
	profile, err := p.ownProfile(ctx)
	if err != nil {
		return err
	}
	if profile == "" {
		return noArtwork()
	}
	c := *p.admin
	auth := c.Auth
	c.Auth = func(r *http.Request) {
		auth(r)
		r.Header.Set("X-Profile-Id", profile)
	}
	var it itemArtwork
	if err := c.Do(ctx, http.MethodGet, apiPrefix+"/catalog/items/"+url.PathEscape(id), nil, nil, &it); err != nil {
		if statusOf(err) == http.StatusForbidden {
			return noArtwork()
		}
		return err
	}
	// An episode's own backdrop is usually a still from it: prefer the series'.
	backdrop := it.SeriesBackdropURL
	if backdrop == "" {
		backdrop = it.BackdropURL
	}
	for kind, raw := range map[string]string{"backdrop": backdrop, "logo": it.LogoURL} {
		// Cache each kind independently, including absent or disallowed artwork.
		e, _ := p.signedPath(raw)
		e.expires = p.now().Add(posterCacheTTL)
		p.posters.put(kind+":"+id, e)
	}
	return nil
}

// ownProfile returns the primary profile of the key's account, or "" when the
// key may not read profiles.
func (p *Provider) ownProfile(ctx context.Context) (string, error) {
	p.profileM.Lock()
	id, until := p.profileID, p.profileUntil
	p.profileM.Unlock()
	if p.now().Before(until) {
		return id, nil
	}
	var col profileCollection
	err := p.admin.Do(ctx, http.MethodGet, apiPrefix+"/profiles", nil, nil, &col)
	if err != nil && statusOf(err) != http.StatusForbidden {
		return "", err
	}
	id = ""
	for _, pr := range col.Items {
		if id == "" || pr.IsPrimary {
			id = pr.ID
		}
	}
	p.profileM.Lock()
	p.profileID, p.profileUntil = id, p.now().Add(posterCacheTTL)
	p.profileM.Unlock()
	return id, nil
}
