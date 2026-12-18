package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/library"
)

// TrigNewMedia fires once per library sync pass that found new items on a
// server (package library). A pass is a batch: an import of 300 episodes
// is one notification listing the first library.MaxDigestItems of them.
const TrigNewMedia Trigger = "new_media"

func init() {
	triggerInfos = append(triggerInfos, TriggerInfo{
		ID: TrigNewMedia, Name: "New media added", Severity: SevInfo, Available: true,
		Description: "A library sync found items that were not on the server before (one notification per sync, about every 6 hours by default). " +
			"Needs a server that can list library items; the first complete sync of a server only records what already exists and never notifies.",
		Fields: []Field{
			{"Count", "int", "Items added (movies, episodes and other items; series are not counted separately)"},
			{"Movies", "int", "Movies added"},
			{"Episodes", "int", "Episodes added"},
			{"Series", "int", "Distinct series of the added episodes"},
			{"Other", "int", "Other items added (music, audiobooks, videos)"},
			{"Items", "list", fmt.Sprintf("The first %d additions; each has Label, Type, Title, SeriesTitle, SeasonNumber, EpisodeNumber and Year", library.MaxDigestItems)},
			{"More", "int", "Additions not listed in Items"},
		},
		Conditions: []string{},
		DedupKey:   "server + sync pass",
	})
	defaults[TrigNewMedia] = defaultTemplate{
		"{{.Count}} new {{if eq .Count 1}}item{{else}}items{{end}} on {{.ServerName}}",
		"Added to {{.ServerName}}: {{.Movies}} movies, {{.Episodes}} episodes{{if .Series}} of {{.Series}} series{{end}}{{if .Other}}, {{.Other}} other items{{end}}." +
			"{{range .Items}}\n- {{.Label}}{{end}}{{if .More}}\n… and {{.More}} more.{{end}}",
	}
}

func newMediaFields(d *library.AddedDigest) map[string]any {
	items := make([]any, 0, len(d.Items))
	for _, it := range d.Items {
		m := map[string]any{"Label": it.Label(), "Type": it.Type, "Title": it.Title, "SeriesTitle": it.SeriesTitle,
			"SeasonNumber": int64(0), "EpisodeNumber": int64(0), "Year": int64(0)}
		if it.SeasonNumber != nil {
			m["SeasonNumber"] = *it.SeasonNumber
		}
		if it.EpisodeNumber != nil {
			m["EpisodeNumber"] = *it.EpisodeNumber
		}
		if it.Year != nil {
			m["Year"] = *it.Year
		}
		items = append(items, m)
	}
	more := d.Count - int64(len(d.Items))
	if more < 0 {
		more = 0
	}
	return map[string]any{"Count": d.Count, "Movies": d.Movies, "Episodes": d.Episodes, "Series": d.Series, "Other": d.Other,
		"Items": items, "More": more}
}

func (s *Service) newMedia(ctx context.Context, serverID int64, d *library.AddedDigest, at time.Time) {
	if d == nil || d.Count == 0 {
		return
	}
	ev := &Event{Trigger: TrigNewMedia, ServerID: serverID, At: at,
		Key:        fmt.Sprintf("server:%d", serverID),
		Occurrence: fmt.Sprintf("new_media:server:%d:%d", serverID, d.Generation),
		Fields:     newMediaFields(d)}
	s.match(ctx, s.withServer(ctx, ev))
}

func sampleNewMedia() map[string]any {
	s, e, e2, y := int64(2), int64(5), int64(6), int64(2024)
	return newMediaFields(&library.AddedDigest{Count: 4, Movies: 1, Episodes: 3, Series: 1, Items: []library.AddedItem{
		{Type: "movie", Title: "Sample Movie", Year: &y},
		{Type: "episode", Title: "Sample Episode", SeriesTitle: "Sample Series", SeasonNumber: &s, EpisodeNumber: &e},
		{Type: "episode", Title: "Another Sample Episode", SeriesTitle: "Sample Series", SeasonNumber: &s, EpisodeNumber: &e2},
	}})
}
