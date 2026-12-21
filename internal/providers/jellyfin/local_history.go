package jellyfin

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local history import: the Playback Reporting plugin keeps PlaybackActivity
// in playback_reporting.db, next to jellyfin.db. The same SELECT statements
// the API path sends to submit_custom_query are run against that file, so the
// rows, their text form and the paging are identical.

var prSchemaColumns = []string{"DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration"}

func validatePlaybackReporting(ctx context.Context, db *sql.DB) error {
	if err := localdb.RequireTables(ctx, db, "PlaybackActivity"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "PlaybackActivity", prSchemaColumns...)
}

// localPlaybackQuery adapts a read-only handle to providers.PlaybackReportingQuery.
func localPlaybackQuery(db *sql.DB) providers.PlaybackReportingQuery {
	return func(ctx context.Context, q string) ([]string, [][]string, string, error) {
		// The column is declared DATETIME, which the driver would parse into a
		// time.Time. The plugin's text is the row identity (PlaybackReportingKey),
		// so it is read back as stored.
		q = strings.Replace(q, "SELECT rowid, DateCreated,", "SELECT rowid, CAST(DateCreated AS TEXT) AS DateCreated,", 1)
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, nil, "", err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return nil, nil, "", err
		}
		var out [][]string
		for rows.Next() {
			v := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range v {
				ptrs[i] = &v[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, nil, "", err
			}
			cells := make([]string, len(cols))
			for i, x := range v {
				cells[i] = cellText(x)
			}
			out = append(out, cells)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, "", err
		}
		return cols, out, "", nil
	}
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05.9999999")
	}
	return ""
}

// localImportHistory streams the plugin's rows from playback_reporting.db.
func (p *Provider) localImportHistory(ctx context.Context, opts providers.HistoryImportOptions, names map[string]string, emit func(providers.HistoricalPlay) error) error {
	return p.local.pr.use(ctx, "history", validatePlaybackReporting, func(db *sql.DB) error {
		return providers.ReadPlaybackReporting(ctx, localPlaybackQuery(db), providers.PRJellyfin, prSource, opts, names, emit)
	})
}
