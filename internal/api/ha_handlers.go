package api

import (
	"database/sql"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// haRoutes serve a small read-only summary for Home Assistant REST sensors
// and similar tools that want flat JSON (docs/home-assistant.md).
func (s *Server) haRoutes() []route {
	return []route{
		{"GET", "/api/v1/ha/summary", "Integrations", "Flat read-only summary for Home Assistant and other REST sensors: stream, transcode and bandwidth totals, server online state and the last played title (needs activity.view, servers.view and history.view)", false,
			P(auth.PermActivityView, auth.PermServersView, auth.PermHistoryView), s.haSummary},
	}
}

// haServer is one entry of the summary's servers list.
type haServer struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Status   string `json:"status"` // online, offline, unknown
	Online   bool   `json:"online"`
	Streams  int    `json:"streams"`
}

// haSummaryBody is the summary. Field names are stable: new fields may be
// added, existing ones are not renamed within a major version.
type haSummaryBody struct {
	GeneratedAt int64 `json:"generated_at"` // Unix ms

	Streams        int `json:"streams"` // every current stream, any state
	StreamsPlaying int `json:"streams_playing"`
	StreamsPaused  int `json:"streams_paused"`
	DirectPlay     int `json:"direct_play"`
	DirectStream   int `json:"direct_stream"`
	Transcodes     int `json:"transcodes"`
	// Bandwidth sums the reported bitrates (output when transcoding,
	// source otherwise); streams without a bitrate add nothing and are
	// counted in StreamsBitrateUnknown.
	BandwidthBPS          int64   `json:"bandwidth_bps"`
	BandwidthMbps         float64 `json:"bandwidth_mbps"`
	StreamsBitrateUnknown int     `json:"streams_bitrate_unknown"`

	ServersTotal   int             `json:"servers_total"`
	ServersOnline  int             `json:"servers_online"`
	ServersOffline int             `json:"servers_offline"`
	ServersUnknown int             `json:"servers_unknown"`
	OfflineServers string          `json:"offline_servers"` // names, comma separated; empty when none
	ServerOnline   map[string]bool `json:"server_online"`   // by server name
	Servers        []haServer      `json:"servers"`

	// The most recently started play (live or finished); null when there is none.
	LastPlayedTitle  *string `json:"last_played_title"`
	LastPlayedUser   *string `json:"last_played_user"`
	LastPlayedServer *string `json:"last_played_server"`
	LastPlayedAt     *int64  `json:"last_played_at"` // Unix ms
}

func haBitrate(s providers.Session) int64 {
	if s.Output != nil && s.Output.Bitrate > 0 {
		return s.Output.Bitrate
	}
	return s.Source.Bitrate
}

func (s *Server) haSummary(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	b := haSummaryBody{GeneratedAt: time.Now().UnixMilli(), ServerOnline: map[string]bool{}, Servers: []haServer{}}
	var offline []string
	for _, snap := range s.Tracker.Snapshots() {
		if !p.CanServer(snap.ServerID) {
			continue
		}
		hs := haServer{ID: snap.ServerID, Name: snap.ServerName, Provider: snap.Provider, Status: snap.Status, Online: snap.Status == "online", Streams: len(snap.Sessions)}
		switch snap.Status {
		case "online":
			b.ServersOnline++
		case "offline":
			b.ServersOffline++
			offline = append(offline, snap.ServerName)
		default:
			hs.Status = "unknown"
			b.ServersUnknown++
		}
		b.ServersTotal++
		b.ServerOnline[snap.ServerName] = hs.Online
		b.Servers = append(b.Servers, hs)
		for _, ls := range snap.Sessions {
			b.Streams++
			switch ls.State {
			case providers.StatePlaying:
				b.StreamsPlaying++
			case providers.StatePaused:
				b.StreamsPaused++
			}
			switch ls.Method {
			case providers.MethodDirectPlay:
				b.DirectPlay++
			case providers.MethodDirectStream:
				b.DirectStream++
			case providers.MethodTranscode:
				b.Transcodes++
			}
			if br := haBitrate(ls.Session); br > 0 {
				b.BandwidthBPS += br
			} else {
				b.StreamsBitrateUnknown++
			}
		}
	}
	b.BandwidthMbps = math.Round(float64(b.BandwidthBPS)/1e6*100) / 100
	b.OfflineServers = strings.Join(offline, ", ")

	cond, args := "1=1", []any(nil)
	if p.ServerScope != nil {
		if len(p.ServerScope) == 0 {
			cond = "0"
		} else {
			cond = "p.server_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(p.ServerScope)), ",") + ")"
			for _, id := range p.ServerScope {
				args = append(args, id)
			}
		}
	}
	var title, series, user, server string
	var at int64
	err := s.DB.R.QueryRowContext(r.Context(), `SELECT p.title, p.series_title, COALESCE(u.name, p.user_name), COALESCE(sv.name,''), p.started_at
		FROM plays p LEFT JOIN media_users u ON u.id=p.media_user_id LEFT JOIN servers sv ON sv.id=p.server_id
		WHERE p.state<>'short' AND `+cond+` ORDER BY p.started_at DESC, p.id DESC LIMIT 1`, args...).Scan(&title, &series, &user, &server, &at)
	switch {
	case err == sql.ErrNoRows:
	case err != nil:
		return err
	default:
		if series != "" {
			title = series + " - " + title
		}
		b.LastPlayedTitle, b.LastPlayedUser, b.LastPlayedServer, b.LastPlayedAt = &title, &user, &server, &at
	}
	return ok(w, b)
}
