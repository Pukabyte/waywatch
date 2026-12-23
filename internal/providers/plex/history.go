package plex

import (
	"context"
	"errors"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const historySource = "plex-history"

// Keep full-history imports separate from catalog paging limits. Never report
// a truncated history as a successful backfill.
const historyMaxPages = 50_000

// ImportHistory reads Plex's own view history (GET
// /status/sessions/history/all, documented as showing every user's history to
// an admin), newest first, page by page.
//
// Plex records a history entry when an item is marked watched (viewedAt) and
// nothing about the play itself. Each entry becomes a completed play that
// starts at viewedAt (marked approximate), with no stop time, no play method,
// no stream details and no watched time; the account id is the user id.
// opts.Since is applied on the client: reading stops at the first entry older
// than it.
func (p *Provider) ImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	for page := range historyMaxPages {
		if err := ctx.Err(); err != nil {
			return err
		}
		q := pageQuery(page*pageSize, pageSize)
		q.Set("sort", "viewedAt:desc")
		var mc metadataContainer
		if err := p.get(ctx, "/status/sessions/history/all", q, &mc); err != nil {
			return err
		}
		rows := mc.MediaContainer.Metadata
		for i := range rows {
			h, err := historyPlay(&rows[i])
			if err != nil {
				if opts.RowError != nil {
					opts.RowError("history "+firstNonEmpty(rows[i].HistoryKey, string(rows[i].RatingKey)), err)
				}
				continue
			}
			if !opts.Since.IsZero() && h.StartedAt.Before(opts.Since) {
				return nil
			}
			if err := emit(h); err != nil {
				return err
			}
		}
		if len(rows) < pageSize {
			return nil
		}
		if ts := mc.MediaContainer.TotalSize; ts != nil && int64((page+1)*pageSize) >= int64(*ts) {
			return nil
		}
	}
	return errors.New("plex: playback history has more pages than one import reads")
}

func historyPlay(m *metadataDTO) (providers.HistoricalPlay, error) {
	if m.ViewedAt <= 0 {
		return providers.HistoricalPlay{}, errors.New("no viewedAt")
	}
	key := m.HistoryKey
	if key == "" {
		if m.RatingKey == "" {
			return providers.HistoricalPlay{}, errors.New("no historyKey or ratingKey")
		}
		key = string(m.RatingKey) + "@" + itoa(int(m.ViewedAt)) + "#" + string(m.AccountID)
	}
	completed := true
	h := providers.HistoricalPlay{
		Key:         "plex:" + key,
		SourceID:    m.HistoryKey,
		Source:      historySource,
		UserID:      string(m.AccountID),
		Item:        mapItem(m),
		DeviceID:    string(m.DeviceID),
		Method:      providers.MethodUnknown,
		StartedAt:   time.Unix(int64(m.ViewedAt), 0).UTC(),
		StartApprox: true,
		Completed:   &completed,
		Extra: map[string]string{
			"plex_viewed_at": "the time Plex marked the item watched",
			"watched_time":   "not recorded by Plex",
		},
	}
	return h, nil
}
