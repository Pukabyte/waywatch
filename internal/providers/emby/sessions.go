package emby

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const ticksPerMS = 10_000

// Sessions implements providers.Provider: GET /Sessions, keeping only
// sessions with a NowPlayingItem and never Waywatch's own WebSocket session.
// Emby has no ActiveWithinSeconds filter, so idle sessions are dropped here.
func (p *Provider) Sessions(ctx context.Context) ([]providers.Session, error) {
	var raw []sessionInfo
	if err := p.client.Do(ctx, http.MethodGet, "/Sessions", nil, nil, &raw); err != nil {
		return nil, err
	}
	return p.mapSessions(raw), nil
}

// mapSessions converts a full session list (from REST or a WebSocket
// "Sessions" push) and prunes transient samples for vanished sessions.
func (p *Provider) mapSessions(raw []sessionInfo) []providers.Session {
	now := p.now()
	out := make([]providers.Session, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for i := range raw {
		s := &raw[i]
		if s.NowPlayingItem == nil || s.NowPlayingItem.ID == "" {
			continue
		}
		if p.cfg.DeviceID != "" && s.DeviceID == p.cfg.DeviceID {
			continue
		}
		seen[speedKey(s)] = true
		out = append(out, p.mapSession(s, now))
	}
	p.speedMu.Lock()
	for k := range p.speed {
		if !seen[k] {
			delete(p.speed, k)
		}
	}
	p.speedMu.Unlock()
	p.pruneOutput(seen, now)
	return out
}

func (p *Provider) mapSession(s *sessionInfo, now time.Time) providers.Session {
	it := s.NowPlayingItem
	addr, remote := parseRemote(s.RemoteEndPoint)
	out := providers.Session{
		ID:            s.ID,
		UserID:        s.UserID,
		UserName:      s.UserName,
		DeviceID:      s.DeviceID,
		DeviceName:    s.DeviceName,
		Client:        s.Client,
		ClientVersion: s.ApplicationVersion,
		RemoteAddress: addr,
		IsRemote:      remote,
		LastActivity:  s.LastActivityDate.Time,
		Item:          mapItem(it),
		Release:       releaseOf(s),
		State:         providers.StatePlaying,
		PositionMS:    s.PlayState.PositionTicks / ticksPerMS,
		Method:        mapMethod(s.PlayState.PlayMethod, s.TranscodingInfo),
	}
	if s.PlayState.IsPaused {
		out.State = providers.StatePaused
	}
	if out.Item.DurationMS == 0 && s.PlayState.MediaSource != nil {
		out.Item.DurationMS = s.PlayState.MediaSource.RunTimeTicks / ticksPerMS
	}

	src := selectStreams(s)
	out.Source = src.info()

	if ti := s.TranscodingInfo; ti != nil {
		out.Transcode = p.mapTranscode(s, ti, src, now)
		out.Output = mapOutput(ti, out.Source)
		out.SubtitleBurnIn = burnIn(ti)
	}
	p.retainPausedOutput(s, &out, now)
	return out
}

// releaseOf reads the name of the version being played, else of the item.
func releaseOf(s *sessionInfo) string {
	it := s.NowPlayingItem
	if ms := s.PlayState.MediaSource; ms != nil && ms.Path != "" {
		return providers.ReleaseTags(ms.Path)
	}
	for i := range it.MediaSources {
		if ms := &it.MediaSources[i]; ms.ID == s.PlayState.MediaSourceID && ms.Path != "" {
			return providers.ReleaseTags(ms.Path)
		}
	}
	return providers.ReleaseTags(it.Path)
}

const (
	outputRetentionTTL = 30 * time.Minute
	maxOutputSamples   = 256
)

// outputIdentity pins retained delivery data to one exact play configuration.
// Missing server identity means no reuse: a wrong output is worse than none.
// Emby omits a stream index when nothing is selected, such as subtitles that
// are off, so an absent index is part of the identity and not a reason to skip.
type outputIdentity struct {
	sessionID, itemID, userID, deviceID, mediaSourceID string
	method                                             providers.PlayMethod
	audioKnown, subtitleKnown                          bool
	audioIndex, subtitleIndex                          int
	source                                             providers.StreamInfo
}

type outputSample struct {
	identity outputIdentity
	output   providers.StreamInfo
	at       time.Time
	position int64
}

func outputID(s *sessionInfo, method providers.PlayMethod, source providers.StreamInfo) (outputIdentity, bool) {
	id := outputIdentity{sessionID: s.ID, userID: s.UserID, deviceID: s.DeviceID, mediaSourceID: s.PlayState.MediaSourceID,
		method: method, source: source}
	if s.NowPlayingItem != nil {
		id.itemID = s.NowPlayingItem.ID
	}
	if s.PlayState.AudioStreamIndex != nil {
		id.audioKnown, id.audioIndex = true, *s.PlayState.AudioStreamIndex
	}
	if s.PlayState.SubtitleStreamIndex != nil {
		id.subtitleKnown, id.subtitleIndex = true, *s.PlayState.SubtitleStreamIndex
	}
	if id.sessionID == "" || id.itemID == "" || id.userID == "" || id.deviceID == "" || id.mediaSourceID == "" ||
		id.method != providers.MethodTranscode || id.source == (providers.StreamInfo{}) {
		return outputIdentity{}, false
	}
	return id, true
}

func usefulOutput(out *providers.StreamInfo) bool {
	return out != nil && *out != (providers.StreamInfo{})
}

// retainPausedOutput uses only Emby's last reported delivery description. It
// never recreates a pipeline from source metadata or transcode counters.
func (p *Provider) retainPausedOutput(s *sessionInfo, out *providers.Session, now time.Time) {
	if !usefulOutput(out.Output) {
		out.Output = nil
	}
	id, valid := outputID(s, out.Method, out.Source)
	if !valid {
		if s.ID != "" {
			p.outputMu.Lock()
			delete(p.output, speedKey(s))
			p.outputMu.Unlock()
		}
		return
	}
	key := speedKey(s)
	p.outputMu.Lock()
	defer p.outputMu.Unlock()
	if usefulOutput(out.Output) {
		if _, exists := p.output[key]; !exists && len(p.output) >= maxOutputSamples {
			p.dropOldestOutput()
		}
		p.output[key] = outputSample{identity: id, output: *out.Output, at: now, position: out.PositionMS}
		return
	}
	// A resumed play without TranscodingInfo must not carry paused output.
	if out.State != providers.StatePaused {
		delete(p.output, key)
		return
	}
	prev, ok := p.output[key]
	if !ok || prev.identity != id || now.Sub(prev.at) < 0 || now.Sub(prev.at) > outputRetentionTTL || significantSeek(prev.position, out.PositionMS) {
		delete(p.output, key)
		return
	}
	cached := prev.output // value copy; callers cannot mutate cache.
	out.Output, out.OutputLastReported = &cached, true
}

func (p *Provider) dropOldestOutput() {
	var oldestKey string
	var oldest time.Time
	for key, sample := range p.output {
		if oldestKey == "" || sample.at.Before(oldest) {
			oldestKey, oldest = key, sample.at
		}
	}
	if oldestKey != "" {
		delete(p.output, oldestKey)
	}
}

func significantSeek(old, current int64) bool {
	const seekTolerance = 30_000
	if old > current {
		return old-current > seekTolerance
	}
	return current-old > seekTolerance
}

func (p *Provider) pruneOutput(seen map[string]bool, now time.Time) {
	p.outputMu.Lock()
	defer p.outputMu.Unlock()
	for key, sample := range p.output {
		if !seen[key] || now.Sub(sample.at) < 0 || now.Sub(sample.at) > outputRetentionTTL {
			delete(p.output, key)
		}
	}
}

// mapMethod maps Emby's PlayMethod enum. When PlayMethod is absent the
// TranscodingInfo is used: re-encoding any stream means transcode, copying
// both means direct stream.
func mapMethod(m string, ti *transcodingInfo) providers.PlayMethod {
	switch m {
	case "DirectPlay":
		return providers.MethodDirectPlay
	case "DirectStream":
		return providers.MethodDirectStream
	case "Transcode":
		return providers.MethodTranscode
	}
	if ti != nil {
		if ti.IsVideoDirect && ti.IsAudioDirect {
			return providers.MethodDirectStream
		}
		return providers.MethodTranscode
	}
	return providers.MethodUnknown
}

// mapItemType maps BaseItemDto.Type to the normalized item type.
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
	case "TvChannel":
		return providers.ItemLiveTV
	case "Video", "MusicVideo":
		return providers.ItemVideo
	}
	return providers.ItemOther
}

func mapItem(it *baseItem) providers.MediaItem {
	m := providers.MediaItem{
		ID:          it.ID,
		Type:        mapItemType(it.Type),
		Title:       it.Name,
		Year:        it.ProductionYear,
		DurationMS:  it.RunTimeTicks / ticksPerMS,
		ImageItemID: imageItemID(it),
		AddedAt:     it.DateCreated.Time,
	}
	if m.Type == providers.ItemEpisode {
		m.SeriesTitle = it.SeriesName
		m.SeasonNumber = it.ParentIndexNumber
		m.EpisodeNumber = it.IndexNumber
	}
	return m
}

// imageItemID picks the item whose artwork best represents it: the series
// for episodes (when the series has a primary image), the album for tracks
// without their own art, otherwise the item itself.
func imageItemID(it *baseItem) string {
	own := it.ImageTags["Primary"] != ""
	switch it.Type {
	case "Episode":
		if it.SeriesID != "" && it.SeriesPrimaryImageTag != "" {
			return it.SeriesID
		}
	case "Audio":
		if !own && it.AlbumID != "" && it.AlbumPrimaryImageTag != "" {
			return it.AlbumID
		}
	}
	if own {
		return it.ID
	}
	if it.PrimaryImageItemID != "" {
		return it.PrimaryImageItemID
	}
	if it.Type == "Episode" && it.SeriesID != "" {
		return it.SeriesID
	}
	return ""
}

// parseRemote extracts the client IP from RemoteEndPoint. The spec types it
// as ipv4; whether a port or IPv6 can appear is UNVERIFIED, so both forms are
// accepted. IsRemote is derived from the address: private (RFC 1918 / ULA),
// loopback and link-local addresses are local; any other parseable address is
// remote. CGNAT (100.64.0.0/10, used by Tailscale) counts as remote. An
// unparseable value yields a nil IsRemote.
func parseRemote(ep string) (string, *bool) {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return "", nil
	}
	host := ep
	if h, _, err := net.SplitHostPort(ep); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ep, nil
	}
	ip = ip.Unmap()
	local := ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	remote := !local
	return ip.WithZone("").String(), &remote
}

// streams is the selected video, audio and subtitle stream of the source.
type streams struct {
	video, audio, sub *mediaStream
	container         string
	bitrate           int64
	width, height     int
}

// selectStreams picks the streams in play. PlayState.MediaSource (4.9+) is
// the most reliable; otherwise the matching NowPlayingItem.MediaSources entry,
// otherwise NowPlayingItem.MediaStreams. Emby 4.10.3 sent no
// PlayState.MediaSource and filled NowPlayingItem.MediaStreams. Whether 4.8
// includes streams is UNVERIFIED: when none are present, the source codecs
// stay empty.
func selectStreams(s *sessionInfo) streams {
	it := s.NowPlayingItem
	st := streams{container: it.Container, bitrate: it.Bitrate, width: it.Width, height: it.Height}
	list := it.MediaStreams
	if ms := s.PlayState.MediaSource; ms != nil {
		if len(ms.MediaStreams) > 0 {
			list = ms.MediaStreams
		}
		if ms.Container != "" {
			st.container = ms.Container
		}
		if ms.Bitrate > 0 {
			st.bitrate = ms.Bitrate
		}
	} else {
		for i := range it.MediaSources {
			ms := &it.MediaSources[i]
			if ms.ID == s.PlayState.MediaSourceID && len(ms.MediaStreams) > 0 {
				list = ms.MediaStreams
				break
			}
		}
	}
	var defAudio, firstAudio *mediaStream
	for i := range list {
		ms := &list[i]
		switch ms.Type {
		case "Video":
			if st.video == nil {
				st.video = ms
			}
		case "Audio":
			if firstAudio == nil {
				firstAudio = ms
			}
			if ms.IsDefault && defAudio == nil {
				defAudio = ms
			}
			if idx := s.PlayState.AudioStreamIndex; idx != nil && *idx == ms.Index {
				st.audio = ms
			}
		case "Subtitle":
			if idx := s.PlayState.SubtitleStreamIndex; idx != nil && *idx >= 0 && *idx == ms.Index {
				st.sub = ms
			}
		}
	}
	if st.audio == nil {
		st.audio = defAudio
	}
	if st.audio == nil {
		st.audio = firstAudio
	}
	return st
}

func (st streams) info() providers.StreamInfo {
	si := providers.StreamInfo{Container: st.container, Bitrate: st.bitrate, Width: st.width, Height: st.height}
	if v := st.video; v != nil {
		si.VideoCodec = v.Codec
		if v.Width > 0 {
			si.Width, si.Height = v.Width, v.Height
		}
		si.Framerate = v.AverageFrameRate
		if si.Framerate == 0 {
			si.Framerate = v.RealFrameRate
		}
		si.HDR = hdrOf(v)
	}
	if a := st.audio; a != nil {
		si.AudioCodec = a.Codec
		si.AudioChannels = a.Channels
	}
	if s := st.sub; s != nil {
		si.SubtitleCodec = s.Codec
	}
	return si
}

// hdrOf normalizes the dynamic range of a video stream. ExtendedVideoType
// (4.8.0.80+) is authoritative. Without it, an HLG transfer function is
// definitive, "SDR" in VideoRange is taken as SDR, and any other VideoRange
// value is kept raw because its value set is undocumented.
func hdrOf(v *mediaStream) string {
	switch v.ExtendedVideoType {
	case "None":
		return "SDR"
	case "Hdr10":
		return "HDR10"
	case "Hdr10Plus":
		return "HDR10+"
	case "HyperLogGamma":
		return "HLG"
	case "DolbyVision":
		return "DOVI"
	case "":
	default:
		return v.ExtendedVideoType
	}
	if strings.EqualFold(v.ColorTransfer, "arib-std-b67") {
		return "HLG"
	}
	if strings.EqualFold(v.VideoRange, "SDR") {
		return "SDR"
	}
	return v.VideoRange
}

// mapTranscode builds TranscodeInfo. Decision mapping:
//
//   - video: "copy" when IsVideoDirect, else "transcode"; "" when neither the
//     source nor the output has a video stream (audio-only items).
//   - audio: "copy" when IsAudioDirect, else "transcode"; "" when no audio.
//
// Emby only reports TranscodingInfo when the server is remuxing or
// transcoding, so "direct" (no server involvement) is never produced here.
func (p *Provider) mapTranscode(s *sessionInfo, ti *transcodingInfo, src streams, now time.Time) *providers.TranscodeInfo {
	t := &providers.TranscodeInfo{Reasons: ti.TranscodeReasons}
	if src.video != nil || ti.VideoCodec != "" {
		t.VideoDecision = decision(ti.IsVideoDirect)
	}
	if src.audio != nil || ti.AudioCodec != "" {
		t.AudioDecision = decision(ti.IsAudioDirect)
	}
	if !ti.IsVideoDirect {
		t.HWAccel = hwAccel(ti)
	}
	// Framerate: TranscodingInfo.Framerate, documented as the transcoder's
	// output fps (semantics UNVERIFIED). Only set for a video re-encode.
	if ti.Framerate != nil && *ti.Framerate > 0 && !ti.IsVideoDirect {
		f := *ti.Framerate
		t.Framerate = &f
	}
	t.Progress = progress(s, ti)
	switch {
	case ti.ProcessStatistics != nil && ti.ProcessStatistics.CurrentCPU != nil:
		c := *ti.ProcessStatistics.CurrentCPU
		t.CPUUsage = &c
	case ti.CurrentCPUUsage != nil: // deprecated pre-4.8 field
		c := *ti.CurrentCPUUsage
		t.CPUUsage = &c
	}
	t.Speed = p.observeSpeed(s, ti, now)
	return t
}

func decision(direct bool) string {
	if direct {
		return "copy"
	}
	return "transcode"
}

// hwAccel describes hardware use from VideoDecoderIsHardware /
// VideoEncoderIsHardware. When Emby names the accelerator (the *HwAccel
// values are undocumented free text) that name is used; otherwise a generic
// "hw decode", "hw encode" or "hw decode+encode". "" means software.
func hwAccel(ti *transcodingInfo) string {
	dec, enc := ti.VideoDecoderIsHardware, ti.VideoEncoderIsHardware
	dn, en := strings.TrimSpace(ti.VideoDecoderHwAccel), strings.TrimSpace(ti.VideoEncoderHwAccel)
	switch {
	case dec && enc:
		switch {
		case dn != "" && strings.EqualFold(dn, en):
			return en
		case dn != "" && en != "":
			return fmt.Sprintf("%s decode + %s encode", dn, en)
		case en != "":
			return en
		case dn != "":
			return dn
		}
		return "hw decode+encode"
	case enc:
		if en != "" {
			return en + " (encode only)"
		}
		return "hw encode"
	case dec:
		if dn != "" {
			return dn + " (decode only)"
		}
		return "hw decode"
	}
	return ""
}

// progress is the percentage of the item transcoded. It is computed from
// TranscodingPositionTicks / RunTimeTicks when both are known, because that
// has unambiguous units. CompletionPercentage (0–100 scale UNVERIFIED) is the
// fallback and is used only when it lies within 0–100.
func progress(s *sessionInfo, ti *transcodingInfo) *float64 {
	run := s.NowPlayingItem.RunTimeTicks
	if run <= 0 && s.PlayState.MediaSource != nil {
		run = s.PlayState.MediaSource.RunTimeTicks
	}
	if ti.TranscodingPositionTicks != nil && *ti.TranscodingPositionTicks > 0 && run > 0 {
		v := min(*ti.TranscodingPositionTicks/float64(run)*100, 100)
		return &v
	}
	if c := ti.CompletionPercentage; c != nil && *c >= 0 && *c <= 100 {
		v := *c
		return &v
	}
	return nil
}

func burnIn(ti *transcodingInfo) *bool {
	// SubtitleBurnIn is only reported when Emby describes the pipeline.
	if len(ti.VideoPipelineInfo) == 0 {
		return nil
	}
	b := false
	check := func(steps []vpStep) {
		for _, st := range steps {
			if st.StepType == "BurnInTextSubs" || st.StepType == "BurnInGraphicSubs" {
				b = true
			}
		}
	}
	check(ti.VideoPipelineInfo)
	for _, sp := range ti.SubtitlePipelineInfos {
		check(sp)
	}
	return &b
}

func hasStep(ti *transcodingInfo, step string) bool {
	for _, st := range ti.VideoPipelineInfo {
		if st.StepType == step {
			return true
		}
	}
	return false
}

// mapOutput describes what the server delivers. Bitrate is in bits/s (a
// 1.5 Mbit/s limit was reported as 1500000 by Emby 4.10.3). HDR: tone mapping
// means SDR output; a copied video stream keeps the source range; otherwise
// unknown.
//
// TranscodingInfo.AudioChannels is not the output channel count: Emby 4.10.3
// reported 6 while its ffmpeg command downmixed the AC-3 5.1 source to stereo
// AAC (-ac 2). It is therefore ignored, and the output channel count is only
// known when audio is copied (then it equals the source).
func mapOutput(ti *transcodingInfo, src providers.StreamInfo) *providers.StreamInfo {
	o := &providers.StreamInfo{
		Container:  ti.Container,
		VideoCodec: ti.VideoCodec,
		AudioCodec: ti.AudioCodec,
		Width:      ti.Width,
		Height:     ti.Height,
		Bitrate:    ti.Bitrate,
	}
	switch {
	case hasStep(ti, "ToneMapping"):
		o.HDR = "SDR"
	case ti.IsVideoDirect:
		o.HDR = src.HDR
		if o.VideoCodec == "" {
			o.VideoCodec = src.VideoCodec
		}
		if o.Width == 0 {
			o.Width, o.Height = src.Width, src.Height
		}
	}
	if ti.IsAudioDirect {
		if o.AudioCodec == "" {
			o.AudioCodec = src.AudioCodec
		}
		o.AudioChannels = src.AudioChannels
	}
	return o
}

// speedSample remembers the transcoder position for one play so the next
// observation can compute speed.
type speedSample struct {
	pos, start float64
	at         time.Time
	speed      *float64 // last computed speed, repeated for observations under a second apart
}

func speedKey(s *sessionInfo) string {
	if s.NowPlayingItem == nil {
		return s.ID
	}
	return s.ID + "|" + s.NowPlayingItem.ID
}

// observeSpeed computes transcode speed as content time transcoded per wall
// second between two observations of TranscodingPositionTicks (1.0 =
// realtime). This is used instead of Framerate / source fps because Emby's
// Framerate semantics are unverified. It is nil on the first observation,
// after a transcoder restart (start position changed or position moved
// back), or when the position did not move (finished or throttled: no rate
// information). An observation less than a second after the stored sample
// repeats the last computed speed. Against Emby 4.10.3 each WebSocket
// session push is mapped and then wakes the tracker's poll a few milliseconds
// later; without this the poll result, which the tracker keeps, never had a
// speed.
func (p *Provider) observeSpeed(s *sessionInfo, ti *transcodingInfo, now time.Time) *float64 {
	if ti.TranscodingPositionTicks == nil {
		return nil
	}
	cur := speedSample{pos: *ti.TranscodingPositionTicks, at: now}
	if ti.TranscodingStartPositionTicks != nil {
		cur.start = *ti.TranscodingStartPositionTicks
	}
	key := speedKey(s)
	p.speedMu.Lock()
	defer p.speedMu.Unlock()
	prev, ok := p.speed[key]
	if !ok || prev.start != cur.start || cur.pos < prev.pos {
		p.speed[key] = cur
		return nil
	}
	dt := now.Sub(prev.at)
	if dt < time.Second {
		// Keep the older sample as a longer baseline.
		if prev.speed == nil {
			return nil
		}
		v := *prev.speed
		return &v
	}
	dpos := cur.pos - prev.pos
	if dpos <= 0 {
		p.speed[key] = cur
		return nil
	}
	v := (dpos / 1e7) / dt.Seconds()
	cur.speed = &v
	p.speed[key] = cur
	out := v
	return &out
}
