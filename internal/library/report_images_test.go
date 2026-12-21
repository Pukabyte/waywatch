package library

import (
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Tracked additions carry the artwork id the newsletter needs: the series
// for an episode, nothing (the caller falls back to the item) otherwise.
func TestAddedBetweenCarriesSeriesImageID(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.run()
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 200))
	ep := episode("e1", "s1", "Pilot", 1, 1)
	ep.AddedAt = time.Date(2026, 12, 1, 12, 30, 0, 0, time.UTC)
	h.fake.set("shows", ep)
	h.run()
	items, ok, err := h.svc.AddedBetween(h.ctx, h.id, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 50)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	var sawEpisode bool
	for _, it := range items {
		if it.Type == providers.ItemEpisode {
			sawEpisode = true
			if it.ImageItemID != "s1" {
				t.Fatalf("episode image id = %q, want the series s1", it.ImageItemID)
			}
		} else if it.ImageItemID != "" {
			t.Fatalf("%s image id = %q", it.Title, it.ImageItemID)
		}
	}
	if !sawEpisode {
		t.Fatalf("no episode among %+v", items)
	}
}
