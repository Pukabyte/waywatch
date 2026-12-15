package imports

import (
	"context"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// parsePlaybackReportingTSV reads a Playback Reporting backup
// (PlaybackReportingBackup-*.tsv). The plugins write every PlaybackActivity
// column joined by tabs, one row per line, with no header and no escaping:
// 9 columns on Jellyfin; 12 on Emby, which adds PauseDuration, RemoteAddress
// and TranscodeReasons. Lines with another column count are reported and
// skipped (a tab or newline inside a name corrupts the line in the source).
func parsePlaybackReportingTSV(ctx context.Context, r io.Reader, _ Options, loc *time.Location, s sink) error {
	lr := newLineReader(r)
	var jellyfin, emby int64
	for {
		line, ok := lr.next()
		if !ok {
			break
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if lr.line%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		where := "line " + strconv.FormatInt(lr.line, 10)
		f := strings.Split(line, "\t")
		row := providers.PlaybackReportingRow{}
		flavor := providers.PRJellyfin
		source := "jellyfin-playback-reporting"
		switch {
		case len(f) == 9:
		case len(f) >= 10 && len(f) <= 12:
			flavor, source = providers.PREmby, "emby-playback-reporting"
			row.PauseDuration, row.HasPause = f[9], true
			if len(f) > 10 {
				row.RemoteAddress = f[10]
			}
			if len(f) > 11 {
				row.TranscodeReasons = f[11]
			}
		default:
			s.rowErr(where, "expected 9 (Jellyfin) or 12 (Emby) tab-separated columns, found "+strconv.Itoa(len(f)))
			continue
		}
		row.DateCreated, row.UserID, row.ItemID, row.ItemType, row.ItemName = f[0], f[1], f[2], f[3], f[4]
		row.PlaybackMethod, row.ClientName, row.DeviceName, row.PlayDuration = f[5], f[6], f[7], f[8]
		h, err := row.Play(flavor, loc, source)
		if err != nil {
			s.rowErr(where, err.Error())
			continue
		}
		if flavor == providers.PREmby {
			emby++
		} else {
			jellyfin++
		}
		if err := s.emit(h); err != nil {
			return err
		}
	}
	if err := lr.err(); err != nil {
		return err
	}
	if jellyfin > 0 && emby > 0 {
		s.notef("The file mixes Jellyfin (%d) and Emby (%d) rows.", jellyfin, emby)
	}
	s.notef("Backups hold user ids only; user names are filled in from the target server's users when you map them.")
	return nil
}
