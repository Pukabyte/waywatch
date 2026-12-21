package silo

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

var _ providers.HistoryImporter = (*Provider)(nil)

const historySource = "silo-playback-history"

// historyMaxPages bounds one import read (200 rows per page: 10 million rows).
const historyMaxPages = 50_000

// historyEntry is AdminPlaybackHistoryEntry from GET
// /api/v2/admin/playback-history (internal/apiv2/admin_playback_history.go in
// Silo; see docs/research/silo-api.md §3.7). Only the fields Waywatch stores
// are declared.
type historyEntry struct {
	SessionID          string     `json:"session_id"`
	UserID             string     `json:"user_id"`
	Username           string     `json:"username"`
	ProfileName        *string    `json:"profile_name"`
	MediaItemID        string     `json:"media_item_id"`
	MediaTitle         string     `json:"media_title"`
	MediaType          string     `json:"media_type"`
	SeriesTitle        *string    `json:"series_title"`
	SeasonNumber       *int       `json:"season_number"`
	EpisodeNumber      *int       `json:"episode_number"`
	LibraryID          *string    `json:"library_id"`
	StartedAt          time.Time  `json:"started_at"`
	EndedAt            *time.Time `json:"ended_at"`
	Completed          *bool      `json:"completed"`
	EndPositionSeconds *float64   `json:"end_position_seconds"`
	DurationSeconds    *float64   `json:"duration_seconds"`
	Measured           bool       `json:"measured"`
	PlayedSeconds      *float64   `json:"played_seconds"`
	PausedSeconds      *float64   `json:"paused_seconds"`
	EndReason          *string    `json:"end_reason"`
	ClientName         *string    `json:"client_name"`
	ClientVersion      *string    `json:"client_version"`
	ClientIP           *string    `json:"client_ip"`
	DeviceID           *string    `json:"device_id"`
	DevicePlatform     *string    `json:"device_platform"`
	PlayMethod         string     `json:"play_method"`
	VideoDecision      *string    `json:"video_decision"`
	AudioDecision      *string    `json:"audio_decision"`
	AdaptationReasons  []string   `json:"adaptation_reasons"`
	SourceVideoCodec   *string    `json:"source_video_codec"`
	SourceResolution   *string    `json:"source_resolution"`
	SourceVideoRange   *string    `json:"source_video_range_type"`
	SourceContainer    *string    `json:"source_container"`
	SourceAudioCodec   *string    `json:"source_audio_codec"`
	SourceHDR          *bool      `json:"source_hdr"`
	SourceBitrateKbps  *int64     `json:"source_bitrate_kbps"`
	SourceAudioCh      *int       `json:"source_audio_channels"`
	TargetVideoCodec   *string    `json:"target_video_codec"`
	TargetAudioCodec   *string    `json:"target_audio_codec"`
	TargetResolution   *string    `json:"target_resolution"`
	TargetAudioCh      *int       `json:"target_audio_channels"`
	TargetBitrateKbps  *int64     `json:"target_bitrate_kbps"`
	TranscodeHWAccel   *string    `json:"transcode_hw_accel"`
	OutputContainer    *string    `json:"output_container"`
}

type historyCollection struct {
	Items []historyEntry `json:"items"`
	Page  *pageInfo      `json:"page,omitempty"`
}

// ImportHistory reads Silo's finished plays from GET
// /api/v2/admin/playback-history (needs admin:monitor:read). Silo lists
// finalized attempts newest first; opts.Since maps to started_after.
func (p *Provider) ImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	if p.local == nil {
		return p.apiImportHistory(ctx, opts, emit)
	}
	// An error from emit is the caller stopping the import, not a database
	// failure, so it must not trigger the API fallback.
	var stopped error
	_, err := localdb.Try(p.local.log, "silo-history",
		func() (struct{}, error) {
			err := p.localImportHistory(ctx, opts, emit)
			var ef *emitFailure
			if errors.As(err, &ef) {
				stopped, err = ef.error, nil
			}
			return struct{}{}, err
		},
		func() (struct{}, error) { return struct{}{}, p.apiImportHistory(ctx, opts, emit) })
	if stopped != nil {
		return stopped
	}
	return err
}

func (p *Provider) apiImportHistory(ctx context.Context, opts providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	cursor := ""
	for range historyMaxPages {
		if err := ctx.Err(); err != nil {
			return err
		}
		q := pageQuery(pageLimit, cursor)
		if !opts.Since.IsZero() {
			q.Set("started_after", opts.Since.UTC().Format(time.RFC3339))
		}
		var col historyCollection
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/playback-history", q, nil, &col); err != nil {
			return forbidden(err, monitorNeed)
		}
		for _, e := range col.Items {
			h, err := e.play()
			if err != nil {
				if opts.RowError != nil {
					opts.RowError("session "+e.SessionID, err)
				}
				continue
			}
			if err := emit(h); err != nil {
				return err
			}
		}
		if col.Page == nil || !col.Page.HasMore || col.Page.NextCursor == "" {
			return nil
		}
		cursor = col.Page.NextCursor
	}
	return errors.New("silo: playback history has more pages than one import reads")
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func secondsMS(v *float64) *int64 {
	if v == nil || *v < 0 || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	ms := int64(math.Round(*v * 1000))
	return &ms
}

func (e historyEntry) play() (providers.HistoricalPlay, error) {
	if e.SessionID == "" || e.StartedAt.IsZero() {
		return providers.HistoricalPlay{}, errors.New("missing session id or start time")
	}
	h := providers.HistoricalPlay{
		Key:           "silo:" + e.SessionID,
		SourceID:      e.SessionID,
		Source:        historySource,
		UserID:        e.UserID,
		UserName:      e.Username,
		Client:        display(str(e.ClientName)),
		ClientVersion: str(e.ClientVersion),
		DeviceID:      str(e.DeviceID),
		DeviceName:    display(str(e.DevicePlatform)), // Silo reports a platform, not a device name
		RemoteAddress: str(e.ClientIP),
		Method:        mapMethod(e.PlayMethod),
		StartedAt:     e.StartedAt,
		Completed:     e.Completed,
		EndPositionMS: secondsMS(e.EndPositionSeconds),
		PausedMS:      secondsMS(e.PausedSeconds),
	}
	h.Item = providers.MediaItem{
		ID:            e.MediaItemID,
		Type:          mapItemType(e.MediaType),
		Title:         e.MediaTitle,
		SeriesTitle:   str(e.SeriesTitle),
		SeasonNumber:  e.SeasonNumber,
		EpisodeNumber: e.EpisodeNumber,
		LibraryID:     str(e.LibraryID),
	}
	if d := secondsMS(e.DurationSeconds); d != nil {
		h.Item.DurationMS = *d
	}
	if e.EndedAt != nil {
		h.StoppedAt = *e.EndedAt
	}
	if played := secondsMS(e.PlayedSeconds); played != nil && e.Measured {
		h.WatchedMS = *played
	} else if !h.StoppedAt.IsZero() {
		// Not measured by Silo: wall-clock time minus recorded pauses.
		w := h.StoppedAt.Sub(h.StartedAt).Milliseconds()
		if h.PausedMS != nil {
			w -= *h.PausedMS
		}
		h.WatchedMS = max(w, 0)
		h.WatchedApprox = true
	}
	if vd, ad := mapDecision(str(e.VideoDecision)), mapDecision(str(e.AudioDecision)); vd != "" || ad != "" || len(e.AdaptationReasons) > 0 {
		h.Transcode = &providers.TranscodeInfo{VideoDecision: vd, AudioDecision: ad, Reasons: e.AdaptationReasons, HWAccel: hwAccel(str(e.TranscodeHWAccel))}
	}
	src := providers.StreamInfo{
		Container:  str(e.SourceContainer),
		VideoCodec: str(e.SourceVideoCodec),
		AudioCodec: str(e.SourceAudioCodec),
		Height:     heightOf(str(e.SourceResolution)),
		Bitrate:    kbps(e.SourceBitrateKbps),
	}
	if e.SourceAudioCh != nil {
		src.AudioChannels = *e.SourceAudioCh
	}
	if r := str(e.SourceVideoRange); r != "" {
		src.HDR = r
	} else if e.SourceHDR != nil && *e.SourceHDR {
		src.HDR = "HDR"
	}
	if src != (providers.StreamInfo{}) {
		h.SourceMedia = &src
	}
	out := providers.StreamInfo{
		Container:  str(e.OutputContainer),
		VideoCodec: str(e.TargetVideoCodec),
		AudioCodec: str(e.TargetAudioCodec),
		Height:     heightOf(str(e.TargetResolution)),
		Bitrate:    kbps(e.TargetBitrateKbps),
	}
	if e.TargetAudioCh != nil {
		out.AudioChannels = *e.TargetAudioCh
	}
	if out != (providers.StreamInfo{}) {
		h.Output = &out
	}
	if r := str(e.EndReason); r != "" || str(e.ProfileName) != "" {
		h.Extra = map[string]string{}
		if r != "" {
			h.Extra["end_reason"] = r
		}
		if pn := str(e.ProfileName); pn != "" {
			h.Extra["profile"] = pn
		}
	}
	return h, nil
}
