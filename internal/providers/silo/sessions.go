package silo

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Sessions lists every live playback session on the server
// (GET /api/v2/admin/sessions, admin:monitor:read).
func (p *Provider) Sessions(ctx context.Context) ([]providers.Session, error) {
	var out []providers.Session
	var live []liveSession
	asked := p.now()
	err := paginate(ctx, func(cursor string) (*pageInfo, error) {
		var col sessionCollection
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/sessions", pageQuery(pageLimit, cursor), nil, &col); err != nil {
			return nil, forbidden(err, "Listing sessions requires the admin:monitor:read scope on an administrator's key")
		}
		for _, s := range col.Items {
			if s.SessionID == "" {
				continue
			}
			m := mapSession(s)
			out = append(out, m)
			live = append(live, liveSession{seq: s.LifecycleSeq, s: m})
		}
		return col.Page, nil
	})
	if err != nil {
		return nil, err
	}
	p.live.replace(live, asked)
	return out, nil
}

func mapSession(s playbackSession) providers.Session {
	method := mapMethod(firstNonEmpty(s.EffectivePlayMethod, s.PlayMethod))
	out := providers.Session{
		ID:            s.SessionID,
		UserID:        s.UserID,
		UserName:      s.Username,
		ProfileName:   s.ProfileName,
		DeviceID:      s.DeviceID,
		DeviceName:    display(firstNonEmpty(s.DevicePlatform, s.ClientLabel, s.ClientName)),
		Client:        display(firstNonEmpty(s.ClientName, s.ClientLabel)),
		ClientVersion: s.ClientVersion,
		RemoteAddress: s.ClientIP,
		IsRemote:      isRemote(s.StreamLocation, s.ClientIP),
		LastActivity:  s.UpdatedAt,
		Item:          sessionItem(s),
		State:         providers.StatePlaying,
		PositionMS:    position(s),
		Method:        method,
		Source:        sourceStream(s),
	}
	if s.PositionUpdatedAt != nil {
		out.PositionAt = *s.PositionUpdatedAt
	}
	if s.IsPaused {
		out.State = providers.StatePaused
	}
	out.Output = outputStream(s, out.Source)
	if method == providers.MethodDirectStream || method == providers.MethodTranscode {
		out.Transcode = &providers.TranscodeInfo{
			VideoDecision: mapDecision(s.VideoDecision),
			AudioDecision: mapDecision(s.AudioDecision),
			Reasons:       append([]string(nil), s.AdaptationReasons...),
			HWAccel:       hwAccel(s.TranscodeHWAccel),
		}
	}
	switch {
	case s.Subtitle != nil:
		b := s.Subtitle.Delivery == "burn_in"
		out.SubtitleBurnIn = &b
	case !s.IsJellyfinClient:
		// Native sessions report subtitle null when no subtitle is shown.
		// Jellyfin-protocol sessions always report null, so stay unknown.
		b := false
		out.SubtitleBurnIn = &b
	}
	return out
}

func sessionItem(s playbackSession) providers.MediaItem {
	id := s.MediaItemID
	if id == "" && s.MediaFileID != "" {
		id = "file:" + s.MediaFileID
	}
	it := providers.MediaItem{
		ID:            id,
		Type:          mapItemType(s.MediaType),
		Title:         s.MediaTitle,
		SeriesTitle:   s.SeriesTitle,
		SeasonNumber:  s.SeasonNumber,
		EpisodeNumber: s.EpisodeNumber,
		ImageItemID:   s.MediaItemID,
	}
	if s.FileDuration != nil && *s.FileDuration > 0 {
		it.DurationMS = int64(*s.FileDuration * 1000)
	}
	return it
}

// position converts Silo's seconds to milliseconds, clamped to the file
// duration. The value is reported as-is: Silo's progress cadence can be
// coarser than the poll interval, and the session state machine uses
// PositionAt (position_updated_at) to tell a repeated report from a fresh one
// instead of Waywatch inventing positions in between.
func position(s playbackSession) int64 {
	ms := int64(s.PositionSeconds * 1000)
	if ms < 0 {
		ms = 0
	}
	if s.FileDuration != nil && *s.FileDuration > 0 {
		if dur := int64(*s.FileDuration * 1000); ms > dur {
			ms = dur
		}
	}
	return ms
}

// mapMethod maps Silo's play methods. direct_stream in Silo means the video
// is copied and only audio is converted, which matches Waywatch's
// direct_stream ("no re-encode of video"); remux copies every stream.
func mapMethod(m string) providers.PlayMethod {
	switch strings.ToLower(m) {
	case "direct":
		return providers.MethodDirectPlay
	case "remux", "direct_stream":
		return providers.MethodDirectStream
	case "transcode":
		return providers.MethodTranscode
	}
	return providers.MethodUnknown
}

// mapDecision converts Silo's per-stream decision to Waywatch's vocabulary
// (direct, copy, transcode).
func mapDecision(d string) string {
	switch strings.ToLower(d) {
	case "remux":
		return "copy"
	case "direct", "transcode":
		return strings.ToLower(d)
	}
	return ""
}

func hwAccel(s string) string {
	if strings.EqualFold(s, "none") {
		return ""
	}
	return s
}

// mapItemType maps Silo's catalog types. Books, manga and podcasts have no
// dedicated Waywatch type and map to other.
func mapItemType(t string) providers.ItemType {
	switch strings.ToLower(t) {
	case "movie":
		return providers.ItemMovie
	case "episode":
		return providers.ItemEpisode
	case "audiobook":
		return providers.ItemAudiobook
	case "track", "song", "music":
		return providers.ItemTrack
	case "video", "trailer", "extra":
		return providers.ItemVideo
	}
	return providers.ItemOther
}

// isRemote prefers Silo's own stream_location and falls back to the client
// address class.
func isRemote(location, ip string) *bool {
	var b bool
	switch location {
	case "remote":
		b = true
		return &b
	case "local":
		return &b
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return nil
	}
	addr = addr.Unmap()
	b = !(addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || cgnat.Contains(addr))
	return &b
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func sourceStream(s playbackSession) providers.StreamInfo {
	src := providers.StreamInfo{
		Container:  s.SourceContainer,
		VideoCodec: s.SourceVideoCodec,
		AudioCodec: s.SourceAudioCodec,
		Bitrate:    kbps(s.SourceBitrateKbps),
	}
	if s.SourceVideoHeight != nil && *s.SourceVideoHeight > 0 {
		src.Height = *s.SourceVideoHeight
	} else {
		src.Height = heightOf(s.SourceResolution)
	}
	if s.SourceAudioChannels != nil {
		src.AudioChannels = *s.SourceAudioChannels
	}
	if s.ToneMapMode != "" {
		// Tone mapping only happens for HDR sources; the exact format
		// (HDR10, DOVI, ...) is not reported on live sessions.
		src.HDR = "HDR"
	}
	if s.Subtitle != nil && s.Subtitle.Codec != nil {
		src.SubtitleCodec = *s.Subtitle.Codec
	}
	return src
}

func outputStream(s playbackSession, src providers.StreamInfo) *providers.StreamInfo {
	out := providers.StreamInfo{Container: s.OutputContainer}
	videoTranscoded := strings.EqualFold(s.VideoDecision, "transcode")
	audioTranscoded := strings.EqualFold(s.AudioDecision, "transcode") || s.TranscodeAudio
	if videoTranscoded || s.TargetVideoCodec != "" {
		out.VideoCodec = s.TargetVideoCodec
		out.Height = heightOf(s.TargetResolution)
	} else {
		out.VideoCodec = src.VideoCodec
		out.Height = src.Height
	}
	if audioTranscoded || s.TargetAudioCodec != "" {
		out.AudioCodec = s.TargetAudioCodec
		if s.TargetAudioChannels != nil {
			out.AudioChannels = *s.TargetAudioChannels
		}
	} else {
		out.AudioCodec = src.AudioCodec
		out.AudioChannels = src.AudioChannels
	}
	out.Bitrate = kbps(s.StreamBitrateKbps)
	if out.Bitrate == 0 {
		out.Bitrate = kbps(s.TargetBitrateKbps)
	}
	if s.ToneMapMode != "" {
		out.HDR = "SDR"
	} else if !videoTranscoded {
		out.HDR = src.HDR
	}
	if s.Subtitle != nil && s.Subtitle.Delivery != "burn_in" {
		switch {
		case s.Subtitle.Format != nil:
			out.SubtitleCodec = *s.Subtitle.Format
		case s.Subtitle.Codec != nil:
			out.SubtitleCodec = *s.Subtitle.Codec
		}
	}
	if out == (providers.StreamInfo{}) {
		return nil
	}
	return &out
}

func kbps(v *int64) int64 {
	if v == nil || *v <= 0 {
		return 0
	}
	return *v * 1000
}

// heightOf parses a size class such as "1080p" or "2160p". Other labels
// ("4k", "sd") are left unknown.
func heightOf(res string) int {
	res = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(res)), "p")
	n, err := strconv.Atoi(res)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// display decodes escaping some clients leave in their names: percent
// escapes ("Plezy%20Linux") and form-style plus signs ("Jellyfin+for+TV").
// Ordinary text, including "C++" and "50% off", is returned unchanged.
func display(s string) string {
	if strings.ContainsAny(s, " \t") {
		return s
	}
	if !strings.Contains(s, "%") && !plusJoined.MatchString(s) {
		return s
	}
	if d, err := url.QueryUnescape(s); err == nil {
		return d
	}
	return s
}

var plusJoined = regexp.MustCompile(`[A-Za-z0-9]\+[A-Za-z0-9]`)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
