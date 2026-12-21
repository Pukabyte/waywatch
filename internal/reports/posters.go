package reports

import (
	"context"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Poster limits. An email carries at most 256 KiB of inline images (see
// notify.Message), the logo included, so posters are small thumbnails.
const (
	posterWidth    = 120 // requested width in pixels
	maxPosters     = 12  // per report
	maxPosterBytes = 32 << 10
	maxPosterTotal = 180 << 10
	posterTimeout  = 8 * time.Second
)

// poster is one fetched thumbnail.
type poster struct {
	ContentType string
	Data        []byte
	cid         string
}

func posterKey(serverID int64, imageID string) string {
	return strconv.FormatInt(serverID, 10) + ":" + imageID
}

// fetchPosters reads thumbnails for the movies and series listed in r, in
// listing order, until a limit is reached. A server that cannot serve
// artwork, or an item without any, is skipped without failing the report.
func (b *builder) fetchPosters(ctx context.Context, r *Recent) map[string]*poster {
	out := map[string]*poster{}
	if r == nil || b.prov == nil {
		return out
	}
	total := 0
	for _, sv := range r.Servers {
		if !sv.Available {
			continue
		}
		pv, err := b.prov.Provider(sv.ServerID)
		if err != nil {
			continue
		}
		f, ok := pv.(providers.ImageFetcher)
		if !ok {
			continue
		}
		var ids []string
		for _, it := range sv.Movies {
			ids = append(ids, it.ImageID)
		}
		for _, sh := range sv.Shows {
			ids = append(ids, sh.ImageID)
		}
		for _, id := range ids {
			if len(out) >= maxPosters || total >= maxPosterTotal {
				return out
			}
			key := posterKey(sv.ServerID, id)
			if id == "" || out[key] != nil {
				continue
			}
			if p := fetchPoster(ctx, f, id); p != nil && total+len(p.Data) <= maxPosterTotal {
				p.cid = fmt.Sprintf("poster%d@waywatch", len(out))
				out[key] = p
				total += len(p.Data)
			}
		}
	}
	return out
}

func fetchPoster(ctx context.Context, f providers.ImageFetcher, id string) *poster {
	cctx, cancel := context.WithTimeout(ctx, posterTimeout)
	defer cancel()
	rc, ct, err := f.Image(cctx, id, "primary", posterWidth)
	if err != nil || rc == nil {
		return nil
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxPosterBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxPosterBytes {
		return nil
	}
	// Mail clients cannot be relied on to show other formats (WebP, SVG).
	ct = strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
	switch ct {
	case "image/jpeg", "image/png", "image/gif":
		return &poster{ContentType: ct, Data: data}
	}
	return nil
}

// posterSrc is the image source of a poster in HTML: a cid: reference in an
// email, a data URI elsewhere. It is empty when there is no poster.
func (d *Data) posterSrc(serverID int64, imageID string, mode LogoMode) template.URL {
	p := d.posters[posterKey(serverID, imageID)]
	if p == nil {
		return ""
	}
	if mode == LogoCID {
		return template.URL("cid:" + p.cid)
	}
	return template.URL("data:" + p.ContentType + ";base64," + base64.StdEncoding.EncodeToString(p.Data))
}

// inlineImages lists the posters as inline email parts.
func (d *Data) inlineImages() []notify.InlineImage {
	out := make([]notify.InlineImage, 0, len(d.posters))
	for _, p := range d.posters {
		out = append(out, notify.InlineImage{ContentID: p.cid, ContentType: p.ContentType, Data: p.Data})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ContentID < out[j].ContentID })
	return out
}
