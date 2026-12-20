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

// Silo serves artwork from signed, expiring, server-relative paths
// (poster_url on catalog rows). Image looks the path up with the API key and
// then fetches it without credentials; the path is treated as opaque.

const (
	posterCacheTTL = 30 * time.Minute // signed URLs last about 4 hours
	posterCacheMax = 2048
	maxImageBytes  = 20 << 20
)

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

// Image implements providers.ImageFetcher. Only primary artwork is available.
func (p *Provider) Image(ctx context.Context, itemID, kind string, _ int) (io.ReadCloser, string, error) {
	if itemID == "" || kind != "primary" {
		return nil, "", &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork of that kind."}
	}
	for attempt := 0; attempt < 2; attempt++ {
		e, cached := p.posters.get(itemID, p.now())
		if !cached {
			var err error
			if e, err = p.lookupPoster(ctx, itemID); err != nil {
				return nil, "", err
			}
			p.posters.put(itemID, e)
		}
		resp, err := p.pub.Raw(ctx, e.path, e.query)
		if err != nil {
			if cached { // the signature may have expired early: ask again once
				p.posters.mu.Lock()
				delete(p.posters.m, itemID)
				p.posters.mu.Unlock()
				continue
			}
			return nil, "", err
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "image/") {
			resp.Body.Close()
			return nil, "", &providers.Error{Kind: providers.ErrProtocol, Op: "GET " + e.path, Err: errors.New("response is not an image")}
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
		u, err := url.Parse(it.PosterURL)
		// Server-relative only: never follow a path to another host.
		if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/api/") || strings.HasPrefix(u.Path, "//") {
			return posterEntry{}, &providers.Error{Kind: providers.ErrProtocol, Op: "image", Err: errors.New("unexpected poster URL")}
		}
		return posterEntry{path: u.Path, query: u.Query(), expires: p.now().Add(posterCacheTTL)}, nil
	}
	return posterEntry{}, &providers.Error{Kind: providers.ErrNotFound, Op: "image", Hint: "This item has no artwork."}
}
