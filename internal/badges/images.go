package badges

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxImage     = 2 << 20
	maxImages    = 32 << 20 // all images in memory together
	imageRetry   = 5 * time.Minute
	imageTimeout = 20 * time.Second
)

// ErrNoImage is returned for a badge without a usable image.
var ErrNoImage = errors.New("no badge image")

// Image is a downloaded badge image.
type Image struct {
	Data []byte
	Type string
}

type imageCache struct {
	mu      sync.Mutex
	size    int
	entries map[int]*imageEntry
}

type imageEntry struct {
	done  chan struct{}
	img   *Image
	retry time.Time // after a failure
}

func (c *imageCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.size, c.entries = 0, map[int]*imageEntry{}
}

// Image returns the image of badge n of the pack with revision rev, from
// memory or from the pack's host.
func (s *Service) Image(ctx context.Context, rev string, n int) (*Image, error) {
	p, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if p == nil || p.rev != rev || n < 0 || n >= len(p.Badges) || p.Badges[n].Image == "" {
		return nil, ErrNoImage
	}
	c := &s.images
	c.mu.Lock()
	e := c.entries[n]
	if e != nil {
		select {
		case <-e.done:
			if e.img == nil && time.Now().After(e.retry) {
				e = nil
			}
		default:
		}
	}
	if e == nil {
		e = &imageEntry{done: make(chan struct{})}
		c.entries[n] = e
		// Not tied to this request: others may be waiting for the result.
		go s.loadImage(context.WithoutCancel(ctx), p.Badges[n].Image, n, e)
	}
	c.mu.Unlock()
	select {
	case <-e.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if e.img == nil {
		return nil, ErrNoImage
	}
	return e.img, nil
}

func (s *Service) loadImage(ctx context.Context, addr string, n int, e *imageEntry) {
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	data, err := s.fetch(ctx, addr, maxImage)
	c := &s.images
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(e.done)
	if ctype := imageType(data); err == nil && ctype != "" {
		e.img = &Image{Data: data, Type: ctype}
	} else {
		e.retry = time.Now().Add(imageRetry)
	}
	if c.entries[n] != e || e.img == nil {
		return // another pack was chosen meanwhile, or nothing to count
	}
	if c.size += len(data); c.size > maxImages {
		c.size, c.entries = len(data), map[int]*imageEntry{n: e}
	}
}

// imageType looks at the content: hosts of packs often send a wrong type.
func imageType(b []byte) string {
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/webp", "image/gif", "image/jpeg":
		return t
	}
	if head := bytes.ToLower(b[:min(len(b), 1024)]); strings.HasPrefix(string(bytes.TrimSpace(head)), "<") && bytes.Contains(head, []byte("<svg")) {
		return "image/svg+xml"
	}
	return ""
}
