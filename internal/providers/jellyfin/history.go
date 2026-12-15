package jellyfin

import (
	"context"
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/providers"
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
	return providers.ReadPlaybackReporting(ctx, p.playbackReportingQuery, providers.PRJellyfin, prSource, opts, names, emit)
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
