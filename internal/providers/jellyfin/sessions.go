package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// activeWithinSeconds trims long-idle sessions from GET /Sessions. The server
// stops any playing session that has not checked in for 5 minutes
// (CheckForIdlePlayback), so 30 minutes can never hide a session that still
// has a NowPlayingItem; it only drops idle clients from the payload.
const activeWithinSeconds = 1800

// ---------------------------------------------------------------- DTOs

type sessionDTO struct {
	ID                 string          `json:"Id"`
	UserID             string          `json:"UserId"`
	UserName           string          `json:"UserName"`
	Client             string          `json:"Client"`
	DeviceName         string          `json:"DeviceName"`
	DeviceID           string          `json:"DeviceId"`
	ApplicationVersion string          `json:"ApplicationVersion"`
	RemoteEndPoint     string          `json:"RemoteEndPoint"`
	LastActivityDate   jfTime          `json:"LastActivityDate"`
	PlayState          *playStateDTO   `json:"PlayState"`
	NowPlayingItem     *itemDTO        `json:"NowPlayingItem"`
	TranscodingInfo    *transcodingDTO `json:"TranscodingInfo"`
}

type playStateDTO struct {
	PositionTicks       *int64 `json:"PositionTicks"`
	IsPaused            bool   `json:"IsPaused"`
	AudioStreamIndex    *int   `json:"AudioStreamIndex"`
	SubtitleStreamIndex *int   `json:"SubtitleStreamIndex"`
	MediaSourceID       string `json:"MediaSourceId"`
	PlayMethod          string `json:"PlayMethod"`
}

type itemDTO struct {
	ID                       string            `json:"Id"`
	Name                     string            `json:"Name"`
	Type                     string            `json:"Type"`
	MediaType                string            `json:"MediaType"`
	SeriesName               string            `json:"SeriesName"`
	SeriesID                 string            `json:"SeriesId"`
	SeriesPrimaryImageTag    string            `json:"SeriesPrimaryImageTag"`
	ParentIndexNumber        *int              `json:"ParentIndexNumber"`
	IndexNumber              *int              `json:"IndexNumber"`
	ProductionYear           *int              `json:"ProductionYear"`
	RunTimeTicks             *int64            `json:"RunTimeTicks"`
	Container                string            `json:"Container"`
	Path                     string            `json:"Path"`
	Width                    *int              `json:"Width"`
	Height                   *int              `json:"Height"`
	DateCreated              jfTime            `json:"DateCreated"`
	MediaStreams             []streamDTO       `json:"MediaStreams"`
	ImageTags                map[string]string `json:"ImageTags"`
	ParentPrimaryImageItemID string            `json:"ParentPrimaryImageItemId"`
	ParentPrimaryImageTag    string            `json:"ParentPrimaryImageTag"`
	AlbumID                  string            `json:"AlbumId"`
	AlbumPrimaryImageTag     string            `json:"AlbumPrimaryImageTag"`
}

type streamDTO struct {
	Type             string   `json:"Type"`
	Index            int      `json:"Index"`
	Codec            string   `json:"Codec"`
	Width            *int     `json:"Width"`
	Height           *int     `json:"Height"`
	BitRate          *int64   `json:"BitRate"`
	AverageFrameRate *float64 `json:"AverageFrameRate"`
	RealFrameRate    *float64 `json:"RealFrameRate"`
	VideoRange       string   `json:"VideoRange"`
	VideoRangeType   string   `json:"VideoRangeType"`
	ColorTransfer    string   `json:"ColorTransfer"`
	DvProfile        *int     `json:"DvProfile"`
	Channels         *int     `json:"Channels"`
	IsDefault        bool     `json:"IsDefault"`
	DeliveryMethod   string   `json:"DeliveryMethod"`
}

type transcodingDTO struct {
	AudioCodec               string     `json:"AudioCodec"`
	VideoCodec               string     `json:"VideoCodec"`
	Container                string     `json:"Container"`
	IsVideoDirect            bool       `json:"IsVideoDirect"`
	IsAudioDirect            bool       `json:"IsAudioDirect"`
	Bitrate                  *int64     `json:"Bitrate"`
	Framerate                *float64   `json:"Framerate"`
	CompletionPercentage     *float64   `json:"CompletionPercentage"`
	Width                    *int       `json:"Width"`
	Height                   *int       `json:"Height"`
	AudioChannels            *int       `json:"AudioChannels"`
	HardwareAccelerationType string     `json:"HardwareAccelerationType"`
	TranscodeReasons         reasonList `json:"TranscodeReasons"`
}

// reasonList decodes TranscodeReasons. The runtime always writes a JSON string
// array (flag enum), but the 10.x specs describe a single string, so a
// comma-separated string ("A, B") is tolerated too.
type reasonList []string

func (r *reasonList) UnmarshalJSON(b []byte) error {
	var arr []string
	if err := json.Unmarshal(b, &arr); err == nil {
		*r = arr
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	*r = out
	return nil
}

// ---------------------------------------------------------------- Sessions

// Sessions returns sessions that have a NowPlayingItem. Idle sessions and
// Waywatch's own WebSocket session are excluded.
func (p *Provider) Sessions(ctx context.Context) ([]providers.Session, error) {
	q := url.Values{"activeWithinSeconds": {strconv.Itoa(activeWithinSeconds)}}
	var raw []sessionDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Sessions", q, nil, &raw); err != nil {
		return nil, err
	}
	return p.mapSessions(raw), nil
}

// mapSessions filters and maps a SessionInfoDto list. It always returns a
// non-nil slice so an empty list is distinguishable from "no list".
func (p *Provider) mapSessions(raw []sessionDTO) []providers.Session {
	out := make([]providers.Session, 0, len(raw))
	for i := range raw {
		s := &raw[i]
		if s.NowPlayingItem == nil || s.NowPlayingItem.ID == "" {
			continue // idle: nothing loaded
		}
		if p.isOwnSession(s) {
			continue
		}
		out = append(out, mapSession(s))
	}
	return out
}

// isOwnSession recognizes the session Jellyfin creates for Waywatch's API-key
// WebSocket (research §6.6): user-less, with our DeviceId.
func (p *Provider) isOwnSession(s *sessionDTO) bool {
	return cleanGuid(s.UserID) == "" && s.DeviceID == p.deviceID
}

func mapSession(s *sessionDTO) providers.Session {
	it := s.NowPlayingItem
	out := providers.Session{
		ID:            s.ID,
		UserID:        cleanGuid(s.UserID),
		UserName:      s.UserName,
		DeviceID:      s.DeviceID,
		DeviceName:    s.DeviceName,
		Client:        s.Client,
		ClientVersion: s.ApplicationVersion,
		RemoteAddress: s.RemoteEndPoint,
		IsRemote:      isRemoteIP(s.RemoteEndPoint),
		LastActivity:  s.LastActivityDate.Time,
		Item:          mapItem(it),
		Release:       providers.ReleaseTags(it.Path),
		State:         providers.StateUnknown,
		Method:        providers.MethodUnknown,
	}
	if ps := s.PlayState; ps != nil {
		if ps.IsPaused {
			out.State = providers.StatePaused
		} else {
			out.State = providers.StatePlaying
		}
		if ps.PositionTicks != nil && *ps.PositionTicks > 0 {
			out.PositionMS = ticksToMS(*ps.PositionTicks)
		}
		out.Method = mapPlayMethod(ps.PlayMethod)
	}

	video, audio, sub := selectStreams(it.MediaStreams, s.PlayState)
	out.Source = sourceInfo(it, video, audio, sub)
	if sub != nil {
		// The API states burn-in only through the subtitle stream's
		// DeliveryMethod, which is usually absent from NowPlayingItem. Leave
		// nil unless it is actually reported.
		switch sub.DeliveryMethod {
		case "Encode":
			out.SubtitleBurnIn = new(true)
		case "Embed", "External", "Hls":
			out.SubtitleBurnIn = new(false)
		}
	}

	if tc := s.TranscodingInfo; tc != nil {
		hasVideo := video != nil
		hasAudio := audio != nil || tc.AudioCodec != ""
		out.Transcode = transcodeInfo(tc, video, hasVideo, hasAudio)
		out.Output = outputInfo(tc, out.Source, hasVideo)
		out.Method = refineMethod(out.Method, tc, hasVideo, hasAudio)
	}
	return out
}

// mapPlayMethod maps PlayState.PlayMethod (Transcode, DirectStream, DirectPlay).
func mapPlayMethod(m string) providers.PlayMethod {
	switch m {
	case "DirectPlay":
		return providers.MethodDirectPlay
	case "DirectStream":
		return providers.MethodDirectStream
	case "Transcode":
		return providers.MethodTranscode
	}
	return providers.MethodUnknown
}

// refineMethod reconciles PlayMethod with TranscodingInfo (research §5.4:
// classify from PlayMethod first, then refine with IsVideoDirect /
// IsAudioDirect). Jellyfin reports HLS remuxes as "Transcode" even when every
// stream is copied; Waywatch's direct_stream means "no stream re-encoded", and
// transcode means "at least one stream re-encoded". DirectPlay is never
// changed: no ffmpeg job should exist for it.
func refineMethod(m providers.PlayMethod, tc *transcodingDTO, hasVideo, hasAudio bool) providers.PlayMethod {
	if m != providers.MethodTranscode && m != providers.MethodDirectStream {
		return m
	}
	reencoded := (hasVideo && !tc.IsVideoDirect) || (hasAudio && !tc.IsAudioDirect)
	if !hasVideo && !hasAudio {
		return m
	}
	if reencoded {
		return providers.MethodTranscode
	}
	return providers.MethodDirectStream
}

// transcodeInfo maps TranscodingInfo. Decision mapping:
//
//   - TranscodingInfo is only present while an ffmpeg job runs for the
//     device, so a stream that is not re-encoded is being copied by ffmpeg:
//     IsVideoDirect/IsAudioDirect true -> "copy", false -> "transcode".
//   - "direct" (untouched file, no ffmpeg) is never produced here: for direct
//     play Jellyfin reports no TranscodingInfo and Transcode stays nil.
//   - A decision is left empty for a stream type the item does not have
//     (IsVideoDirect is false for audio-only items because there is no output
//     video codec, which is not a transcode).
func transcodeInfo(tc *transcodingDTO, video *streamDTO, hasVideo, hasAudio bool) *providers.TranscodeInfo {
	t := &providers.TranscodeInfo{}
	if hasVideo {
		t.VideoDecision = decision(tc.IsVideoDirect)
	}
	if hasAudio {
		t.AudioDecision = decision(tc.IsAudioDirect)
	}
	if len(tc.TranscodeReasons) > 0 {
		t.Reasons = append([]string(nil), tc.TranscodeReasons...)
	}
	// HardwareAccelerationType is the server's configured encoder option, not
	// proof the GPU was used for this job; "none" means software.
	if hw := strings.ToLower(strings.TrimSpace(tc.HardwareAccelerationType)); hw != "none" {
		t.HWAccel = hw
	}
	if tc.Framerate != nil && *tc.Framerate > 0 {
		f := *tc.Framerate
		t.Framerate = &f
		// Speed = encoder frames per second / source frames per second, the
		// same ratio ffmpeg prints as "speed". Only when both are known.
		if src := frameRate(video); src > 0 {
			sp := f / src
			t.Speed = &sp
		}
	}
	if tc.CompletionPercentage != nil {
		pr := *tc.CompletionPercentage
		t.Progress = &pr
	}
	return t
}

func decision(direct bool) string {
	if direct {
		return "copy"
	}
	return "transcode"
}

// outputInfo describes what ffmpeg delivers. TranscodingInfo.Framerate is the
// encoder's throughput, not the output frame rate, so Output.Framerate is only
// set when video is copied (then it equals the source). Output HDR is likewise
// only known when video is copied (a re-encode may tone-map).
func outputInfo(tc *transcodingDTO, src providers.StreamInfo, hasVideo bool) *providers.StreamInfo {
	o := &providers.StreamInfo{
		Container:  tc.Container,
		VideoCodec: tc.VideoCodec,
		AudioCodec: tc.AudioCodec,
	}
	if tc.Width != nil {
		o.Width = *tc.Width
	}
	if tc.Height != nil {
		o.Height = *tc.Height
	}
	if tc.Bitrate != nil && *tc.Bitrate > 0 {
		o.Bitrate = *tc.Bitrate
	}
	if tc.AudioChannels != nil {
		o.AudioChannels = *tc.AudioChannels
	}
	if hasVideo && tc.IsVideoDirect {
		if o.VideoCodec == "" || o.VideoCodec == "copy" {
			o.VideoCodec = src.VideoCodec
		}
		if o.Width == 0 && o.Height == 0 {
			o.Width, o.Height = src.Width, src.Height
		}
		o.Framerate = src.Framerate
		o.HDR = src.HDR
	}
	if !hasVideo {
		o.VideoCodec = ""
	}
	if tc.IsAudioDirect && (o.AudioCodec == "" || o.AudioCodec == "copy") {
		o.AudioCodec = src.AudioCodec
	}
	return o
}

// selectStreams picks the streams being played: the audio and subtitle
// streams by PlayState index, else the default (or first) audio stream; the
// default (or first) video stream. A subtitle is returned only when PlayState
// selects one (index -1 or absent means subtitles off).
func selectStreams(streams []streamDTO, ps *playStateDTO) (video, audio, sub *streamDTO) {
	byIndex := func(typ string, idx *int) *streamDTO {
		if idx == nil || *idx < 0 {
			return nil
		}
		for i := range streams {
			if streams[i].Type == typ && streams[i].Index == *idx {
				return &streams[i]
			}
		}
		return nil
	}
	firstDefault := func(typ string) *streamDTO {
		var first *streamDTO
		for i := range streams {
			if streams[i].Type != typ {
				continue
			}
			if streams[i].IsDefault {
				return &streams[i]
			}
			if first == nil {
				first = &streams[i]
			}
		}
		return first
	}
	video = firstDefault("Video")
	if ps != nil {
		audio = byIndex("Audio", ps.AudioStreamIndex)
		sub = byIndex("Subtitle", ps.SubtitleStreamIndex)
	}
	if audio == nil {
		audio = firstDefault("Audio")
	}
	return video, audio, sub
}

// sourceInfo describes the stored media. Bitrate is the sum of the selected
// video and audio stream bitrates: NowPlayingItem has no MediaSources, so the
// container bitrate is not available without another request.
func sourceInfo(it *itemDTO, video, audio, sub *streamDTO) providers.StreamInfo {
	si := providers.StreamInfo{Container: containerName(it.Container, it.Path)}
	if video != nil {
		si.VideoCodec = video.Codec
		if video.Width != nil {
			si.Width = *video.Width
		}
		if video.Height != nil {
			si.Height = *video.Height
		}
		if video.BitRate != nil && *video.BitRate > 0 {
			si.Bitrate += *video.BitRate
		}
		si.Framerate = frameRate(video)
		si.HDR = hdrLabel(video)
	}
	if si.Width == 0 && si.Height == 0 && video != nil {
		if it.Width != nil {
			si.Width = *it.Width
		}
		if it.Height != nil {
			si.Height = *it.Height
		}
	}
	if audio != nil {
		si.AudioCodec = audio.Codec
		if audio.Channels != nil {
			si.AudioChannels = *audio.Channels
		}
		if audio.BitRate != nil && *audio.BitRate > 0 {
			si.Bitrate += *audio.BitRate
		}
	}
	if sub != nil {
		si.SubtitleCodec = sub.Codec
	}
	return si
}

// containerName turns the demuxer list Jellyfin reports for some formats
// into one container name. Jellyfin 12.4 reported an MP4 file's Container as
// "mov,mp4,m4a,3gp,3g2,mj2" (ffprobe's format name) and an MKV as "mkv". When
// the value is a list, the entry matching the file extension is used, else
// the first entry.
func containerName(c, path string) string {
	if !strings.Contains(c, ",") {
		return c
	}
	parts := strings.Split(c, ",")
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.ReplaceAll(path, "\\", "/")), "."))
	for _, p := range parts {
		if p = strings.TrimSpace(p); ext != "" && strings.EqualFold(p, ext) {
			return strings.ToLower(p)
		}
	}
	return strings.TrimSpace(parts[0])
}

func frameRate(s *streamDTO) float64 {
	if s == nil {
		return 0
	}
	if s.AverageFrameRate != nil && *s.AverageFrameRate > 0 {
		return *s.AverageFrameRate
	}
	if s.RealFrameRate != nil && *s.RealFrameRate > 0 {
		return *s.RealFrameRate
	}
	return 0
}

// hdrLabel normalizes VideoRangeType to SDR, HDR10, HDR10+, HLG or DOVI.
// Every Dolby Vision variant (DOVIWithHDR10, DOVIWithEL, ...) becomes DOVI.
// Unknown values are kept raw. When VideoRangeType is missing (older
// servers), VideoRange plus the transfer function and DV profile are used.
func hdrLabel(s *streamDTO) string {
	switch rt := s.VideoRangeType; {
	case rt == "SDR":
		return "SDR"
	case rt == "HDR10":
		return "HDR10"
	case rt == "HDR10Plus":
		return "HDR10+"
	case rt == "HLG":
		return "HLG"
	case rt == "DOVIInvalid":
		return rt // invalid DV metadata: keep raw rather than claim DV
	case strings.HasPrefix(rt, "DOVI"):
		return "DOVI"
	case rt != "" && rt != "Unknown":
		return rt
	}
	if s.DvProfile != nil {
		return "DOVI"
	}
	switch s.VideoRange {
	case "SDR":
		return "SDR"
	case "HDR":
		switch strings.ToLower(s.ColorTransfer) {
		case "smpte2084":
			return "HDR10"
		case "arib-std-b67":
			return "HLG"
		}
		return "HDR"
	}
	return ""
}

// mapItemType maps BaseItemKind to Waywatch's item types.
func mapItemType(t string) providers.ItemType {
	switch t {
	case "Movie":
		return providers.ItemMovie
	case "Episode":
		return providers.ItemEpisode
	case "Audio":
		return providers.ItemTrack
	case "AudioBook":
		return providers.ItemAudiobook
	case "TvChannel", "LiveTvProgram", "LiveTvChannel", "Program":
		return providers.ItemLiveTV
	case "Video", "MusicVideo":
		return providers.ItemVideo
	}
	return providers.ItemOther
}

func mapItem(it *itemDTO) providers.MediaItem {
	m := providers.MediaItem{
		ID:          it.ID,
		Type:        mapItemType(it.Type),
		Title:       it.Name,
		AddedAt:     it.DateCreated.Time,
		ImageItemID: imageItemID(it),
	}
	if it.ProductionYear != nil && *it.ProductionYear > 0 {
		y := *it.ProductionYear
		m.Year = &y
	}
	if it.RunTimeTicks != nil && *it.RunTimeTicks > 0 {
		m.DurationMS = ticksToMS(*it.RunTimeTicks)
	}
	if m.Type == providers.ItemEpisode {
		m.SeriesTitle = it.SeriesName
		if it.ParentIndexNumber != nil {
			v := *it.ParentIndexNumber
			m.SeasonNumber = &v
		}
		if it.IndexNumber != nil {
			v := *it.IndexNumber
			m.EpisodeNumber = &v
		}
	}
	return m
}

// imageItemID picks the item whose artwork represents it: the series poster
// for episodes, the album cover for tracks, else the item's own primary
// image, else the parent primary image.
func imageItemID(it *itemDTO) string {
	switch it.Type {
	case "Episode", "Season":
		if it.SeriesID != "" && it.SeriesPrimaryImageTag != "" {
			return it.SeriesID
		}
	case "Audio":
		if it.AlbumID != "" && it.AlbumPrimaryImageTag != "" {
			return it.AlbumID
		}
	}
	if it.ImageTags["Primary"] != "" {
		return it.ID
	}
	if it.ParentPrimaryImageItemID != "" && it.ParentPrimaryImageTag != "" {
		return it.ParentPrimaryImageItemID
	}
	return ""
}

// isRemoteIP derives IsRemote from RemoteEndPoint (an IP without port):
// loopback, RFC 1918 / ULA private and link-local addresses are local; other
// global unicast addresses are remote. CGNAT space (100.64.0.0/10, also used
// by Tailscale) and anything unparseable stay nil because the answer would be
// a guess. This reflects the address Jellyfin saw, so a reverse proxy without
// forwarded-header configuration makes every client look local.
func isRemoteIP(s string) *bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback(), addr.IsPrivate(), addr.IsLinkLocalUnicast():
		return new(false)
	case cgnat.Contains(addr):
		return nil
	case addr.IsGlobalUnicast():
		return new(true)
	}
	return nil
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")
