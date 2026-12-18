package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/library"
)

func TestNewMediaDigestIsOneNotificationPerPassAndServer(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigNewMedia, ChannelIDs: []int64{ch}, ServerIDs: []int64{h.server}})
	s, e, y := int64(1), int64(2), int64(2020)
	d := &library.AddedDigest{ServerID: h.server, Generation: 4, Count: 30, Movies: 1, Episodes: 29, Series: 2,
		Items: []library.AddedItem{{Type: "movie", Title: "Arrival", Year: &y}, {Type: "episode", Title: "Two", SeriesTitle: "Show", SeasonNumber: &s, EpisodeNumber: &e}}}
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicLibraryAdded, ServerID: h.server, At: h.now, Data: d})
	// The same pass again (a duplicate publish) and another server's pass.
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicLibraryAdded, ServerID: h.server, At: h.now, Data: d})
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicLibraryAdded, ServerID: h.other, At: h.now,
		Data: &library.AddedDigest{ServerID: h.other, Generation: 1, Count: 1, Movies: 1, Items: []library.AddedItem{{Type: "movie", Title: "X"}}}})
	jobs := h.drain()
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d", len(jobs))
	}
	ev := jobs[0].ev
	if ev.Fields["Count"] != int64(30) || ev.Fields["More"] != int64(28) || ev.ServerName != "Home" {
		t.Fatalf("fields = %+v", ev.Fields)
	}
	r := render(Template{}, ev, nil, false)
	if r.Title != "30 new items on Home" || !strings.Contains(r.Body, "- Arrival (2020)") || !strings.Contains(r.Body, "- Show S01E02 - Two") ||
		!strings.Contains(r.Body, "and 28 more") {
		t.Fatalf("rendered %q / %q", r.Title, r.Body)
	}
}

func TestNewMediaIsAvailableWithSample(t *testing.T) {
	var found bool
	for _, ti := range Triggers() {
		if ti.ID == TrigNewMedia {
			found = ti.Available
		}
	}
	if !found {
		t.Fatal("new_media is not an available trigger")
	}
	ev := sampleEvent(TrigNewMedia, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	r := render(Template{}, ev, nil, false)
	if !strings.Contains(r.Body, "Sample Series S02E05 - Sample Episode") || !strings.Contains(r.Title, "4 new items") {
		t.Fatalf("sample = %q / %q", r.Title, r.Body)
	}
}
