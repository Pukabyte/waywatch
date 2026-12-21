package reports

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// fakeArt is a recently-added source that also serves artwork.
type fakeArt struct {
	fakeRecent
	images map[string]struct {
		ct   string
		data []byte
	}
	asked []string
}

func (f *fakeArt) Image(_ context.Context, id, kind string, w int) (io.ReadCloser, string, error) {
	f.asked = append(f.asked, id)
	im, ok := f.images[id]
	if !ok {
		return nil, "", errors.New("no artwork")
	}
	return io.NopCloser(bytes.NewReader(im.data)), im.ct, nil
}

func TestPostersInRecentlyAddedEmailAndPreview(t *testing.T) {
	h := newHarness(t)
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	jpg := []byte("\xff\xd8\xff\xe0fakejpeg")
	art := &fakeArt{fakeRecent: fakeRecent{items: []providers.MediaItem{
		{ID: "m1", Title: "Movie One", Type: providers.ItemMovie, AddedAt: at},
		{ID: "m2", Title: "No Art", Type: providers.ItemMovie, AddedAt: at},
		{ID: "m3", Title: "Webp Art", Type: providers.ItemMovie, AddedAt: at},
		{ID: "e1", Title: "Pilot", SeriesTitle: "Show", Type: providers.ItemEpisode, ImageItemID: "s1", AddedAt: at},
	}}, images: map[string]struct {
		ct   string
		data []byte
	}{
		"m1": {"image/jpeg", jpg}, "m3": {"image/webp", []byte("RIFFxxxxWEBP")}, "s1": {"image/png; charset=binary", []byte("\x89PNGxx")},
	}}
	h.src[h.home] = art
	off := false
	in := Input{Name: "x", Enabled: &off, Sections: []Section{SecRecentlyAdded}, ServerIDs: []int64{h.home}, Schedule: Schedule{Frequency: Weekly},
		Branding: Branding{ShowPosters: true, ShowLogo: true}}
	p, _ := h.svc.CurrentPeriod(in)
	p.From, p.To = at.Add(-24*time.Hour), at.Add(24*time.Hour)
	d, err := h.svc.Build(h.ctx, in, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.posters) != 2 {
		t.Fatalf("posters = %d, want 2 (jpeg movie, png series): %v", len(d.posters), d.posters)
	}
	m, err := Message(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Inline) != 3 { // logo + 2 posters
		t.Fatalf("inline images = %d", len(m.Inline))
	}
	for _, im := range m.Inline {
		if !strings.Contains(m.HTML, "cid:"+im.ContentID) {
			t.Fatalf("html does not reference %s", im.ContentID)
		}
	}
	web, _ := RenderHTML(d, LogoDataURI)
	if !strings.Contains(web, "data:image/jpeg;base64,") || strings.Contains(web, "cid:poster") {
		t.Fatal("previews must embed posters as data URIs")
	}
	// The JSON document never carries image ids or bytes.
	var buf bytes.Buffer
	if err := RenderJSON(&buf, d); err != nil || strings.Contains(buf.String(), "image") {
		t.Fatalf("json: %v", err)
	}

	// Off by default: no artwork is requested.
	art.asked = nil
	in.Branding.ShowPosters = false
	d, err = h.svc.Build(h.ctx, in, p, nil)
	if err != nil || len(d.posters) != 0 || len(art.asked) != 0 {
		t.Fatalf("posters off: %v %d %v", err, len(d.posters), art.asked)
	}
}

func TestPosterLimits(t *testing.T) {
	big := make([]byte, maxPosterBytes+1)
	art := &fakeArt{images: map[string]struct {
		ct   string
		data []byte
	}{"a": {"image/jpeg", big}}}
	if fetchPoster(context.Background(), art, "a") != nil {
		t.Fatal("oversized poster accepted")
	}
}
