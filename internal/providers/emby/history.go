package emby

import (
	"context"
	"net/http"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

var _ providers.HistoryImporter = (*Provider)(nil)

// prSource labels imported rows.
const prSource = "emby-playback-reporting"

// ImportHistory reads the Playback Reporting plugin's PlaybackActivity table
// through POST /emby/user_usage_stats/submit_custom_query (plugin service
// UserActivityAPI, administrators only). Emby's table adds PauseDuration,
// RemoteAddress and TranscodeReasons; databases without them are read with
// the base columns. Names come from the user list because the table stores
// ids only. Without the plugin the server answers 404 and the import fails
// with ErrUnsupported.
//
// That Emby's catalog build of the plugin matches the public source this is
// based on is unverified.
func (p *Provider) ImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	names := map[string]string{}
	if users, err := p.Users(ctx); err == nil {
		for _, u := range users {
			names[u.ID] = u.Name
		}
	}
	if strings.TrimSpace(p.cfg.LocalDB) == "" {
		return p.importHistoryAPI(ctx, opts, names, emit)
	}
	var late error
	_, err := localdb.Try(p.logger(), "emby history",
		func() (struct{}, error) { return struct{}{}, p.importHistoryLocal(ctx, opts, names, emit, &late) },
		func() (struct{}, error) { return struct{}{}, p.importHistoryAPI(ctx, opts, names, emit) })
	if err == nil {
		err = late
	}
	return err
}

func (p *Provider) importHistoryAPI(ctx context.Context, opts providers.HistoryImportOptions, names map[string]string, emit func(providers.HistoricalPlay) error) error {
	return providers.ReadPlaybackReporting(ctx, p.playbackReportingQuery, providers.PREmby, prSource, opts, names, emit)
}

func (p *Provider) playbackReportingQuery(ctx context.Context, sql string) ([]string, [][]string, string, error) {
	var res providers.PlaybackReportingResponse
	err := p.client.Do(ctx, http.MethodPost, "/user_usage_stats/submit_custom_query", nil,
		providers.PlaybackReportingRequest{CustomQueryString: sql}, &res)
	if err != nil {
		if providers.KindOf(err) == providers.ErrNotFound {
			return nil, nil, "", &providers.Error{Kind: providers.ErrUnsupported, Op: "POST /user_usage_stats/submit_custom_query", Err: err,
				Hint: "The Playback Reporting plugin is not installed on this Emby server."}
		}
		return nil, nil, "", err
	}
	return res.Columns, res.Rows(), res.Message, nil
}
