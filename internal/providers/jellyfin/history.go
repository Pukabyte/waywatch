package jellyfin

import (
	"context"
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

var _ providers.HistoryImporter = (*Provider)(nil)

// prSource labels imported rows.
const prSource = "jellyfin-playback-reporting"

// ImportHistory reads the Playback Reporting plugin's PlaybackActivity table
// through POST /user_usage_stats/submit_custom_query (plugin controller
// PlaybackReportingActivityController, which requires an administrator).
// The table stores user ids only, so names come from GET /Users; deleted
// users keep an empty name. Without the plugin the server answers 404 and
// the import fails with ErrUnsupported.
func (p *Provider) ImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	names := map[string]string{}
	if users, err := p.Users(ctx); err == nil {
		for _, u := range users {
			names[u.ID] = u.Name
		}
	}
	api := func() error {
		return providers.ReadPlaybackReporting(ctx, p.playbackReportingQuery, providers.PRJellyfin, prSource, opts, names, emit)
	}
	if p.local == nil {
		return api()
	}
	// Prefer playback_reporting.db. A failure before any row was emitted falls
	// back to the API; after that the import cannot be restarted without
	// emitting rows twice, so the error is returned.
	var emitted bool
	var stop error // an error from emit itself or after partial output: never retried
	_, err := localdb.Try(p.local.log, "jellyfin history", func() (struct{}, error) {
		err := p.localImportHistory(ctx, opts, names, func(h providers.HistoricalPlay) error {
			emitted = true
			if err := emit(h); err != nil {
				stop = err
				return err
			}
			return nil
		})
		if err != nil && (emitted || ctx.Err() != nil) && stop == nil {
			stop = err
		}
		return struct{}{}, err
	}, func() (struct{}, error) {
		if stop != nil {
			return struct{}{}, stop
		}
		return struct{}{}, api()
	})
	return err
}

func (p *Provider) playbackReportingQuery(ctx context.Context, sql string) ([]string, [][]string, string, error) {
	var res providers.PlaybackReportingResponse
	err := p.c.Do(ctx, http.MethodPost, "/user_usage_stats/submit_custom_query", nil,
		providers.PlaybackReportingRequest{CustomQueryString: sql}, &res)
	if err != nil {
		if providers.KindOf(err) == providers.ErrNotFound {
			return nil, nil, "", &providers.Error{Kind: providers.ErrUnsupported, Op: "POST /user_usage_stats/submit_custom_query", Err: err,
				Hint: "The Playback Reporting plugin is not installed or not active on this Jellyfin server."}
		}
		return nil, nil, "", err
	}
	return res.Columns, res.Rows(), res.Message, nil
}
