package plex

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const (
	// An item's own media rarely changes while it plays, and a session whose
	// media is not in a cached answer older than sourceRetry asks again.
	sourceTTL      = 6 * time.Hour
	sourceRetry    = 10 * time.Minute
	sourceFailTTL  = time.Minute
	maxSourceCache = 2000
)

type sourceEntry struct {
	at     time.Time
	media  []mediaDTO
	failed bool
}

func (e sourceEntry) fresh(now time.Time) bool {
	if e.failed {
		return now.Sub(e.at) < sourceFailTTL
	}
	return now.Sub(e.at) < sourceTTL
}

// Sessions lists current playbacks (GET /status/sessions, admin only).
func (p *Provider) Sessions(ctx context.Context) ([]providers.Session, error) {
	var mc metadataContainer
	asked := p.now()
	if err := p.get(ctx, "/status/sessions", nil, &mc); err != nil {
		return nil, err
	}
	read := p.now()
	out := make([]providers.Session, 0, len(mc.MediaContainer.Metadata))
	live := make([]*liveSession, 0, len(mc.MediaContainer.Metadata))
	for i := range mc.MediaContainer.Metadata {
		m := &mc.MediaContainer.Metadata[i]
		s := mapSession(m)
		if s.ID == "" {
			continue
		}
		if s.Method != providers.MethodDirectPlay && s.Method != providers.MethodUnknown && string(m.RatingKey) != "" {
			// The session's Media is the delivered output; read the source.
			if med := p.sessionSource(ctx, m); med != nil {
				part := selectedPart(med)
				s.Source = streamInfo(med, part)
				if part != nil && part.File != "" {
					s.Release = providers.ReleaseTags(part.File)
				}
			}
			if t := m.TranscodeSession; t != nil {
				if s.Source.VideoCodec == "" {
					s.Source.VideoCodec = t.SourceVideoCodec
				}
				if s.Source.AudioCodec == "" {
					s.Source.AudioCodec = t.SourceAudioCodec
				}
			}
		}
		s.PositionAt = read
		out = append(out, s)
		live = append(live, newLiveSession(m, s))
	}
	p.live.replace(live, asked, read)
	return out, nil
}

// sessionSource is the library Media a converted session plays.
func (p *Provider) sessionSource(ctx context.Context, m *metadataDTO) *mediaDTO {
	src, age := p.sourceMedia(ctx, string(m.RatingKey), sourceTTL)
	med := pickSourceMedia(src, selectedMedia(m))
	if med == nil && src != nil && age >= sourceRetry {
		src, _ = p.sourceMedia(ctx, string(m.RatingKey), sourceRetry) // the file may have been replaced
		med = pickSourceMedia(src, selectedMedia(m))
	}
	return med
}

// sourceMedia returns the Media of an item from GET /library/metadata/{id}
// and the age of that answer, reusing one younger than maxAge. Failures return
// nil and are not repeated for sourceFailTTL: the source stays unknown.
func (p *Provider) sourceMedia(ctx context.Context, ratingKey string, maxAge time.Duration) ([]mediaDTO, time.Duration) {
	now := p.now()
	p.srcMu.Lock()
	if e, ok := p.srcCache[ratingKey]; ok && e.fresh(now) && now.Sub(e.at) < maxAge {
		p.srcMu.Unlock()
		return e.media, now.Sub(e.at)
	}
	p.srcMu.Unlock()
	var mc metadataContainer
	entry := sourceEntry{at: now}
	if err := p.get(ctx, "/library/metadata/"+url.PathEscape(ratingKey), nil, &mc); err != nil || len(mc.MediaContainer.Metadata) == 0 {
		if ctx.Err() != nil {
			return nil, 0 // our own timeout says nothing about the item
		}
		entry.failed = true
	} else {
		entry.media = mc.MediaContainer.Metadata[0].Media
	}
	p.srcMu.Lock()
	if len(p.srcCache) >= maxSourceCache {
		for k, e := range p.srcCache {
			if !e.fresh(now) || len(p.srcCache) >= maxSourceCache {
				delete(p.srcCache, k)
			}
		}
	}
	p.srcCache[ratingKey] = entry
	p.srcMu.Unlock()
	return entry.media, 0
}

// pickSourceMedia chooses the library Media the session plays: the one with
// the session Media's id, else the only one.
func pickSourceMedia(src []mediaDTO, sess *mediaDTO) *mediaDTO {
	if sess != nil && sess.ID != "" {
		for i := range src {
			if src[i].ID == sess.ID {
				return &src[i]
			}
		}
	}
	if len(src) == 1 {
		return &src[0]
	}
	return nil
}

func mapSession(m *metadataDTO) providers.Session {
	s := providers.Session{
		Item:       mapItem(m),
		PositionMS: int64(m.ViewOffset),
		State:      providers.StateUnknown,
		Method:     providers.MethodUnknown,
	}
	if m.Session != nil {
		s.ID = m.Session.ID
	}
	if s.ID == "" {
		s.ID = string(m.SessionKey)
	}
	if u := m.User; u != nil {
		s.UserID, s.UserName = string(u.ID), u.Title
	}
	if pl := m.Player; pl != nil {
		if s.UserID == "" {
			s.UserID = string(pl.UserID)
		}
		s.DeviceID = pl.MachineIdentifier
		s.DeviceName = pl.Title
		s.Client = pl.Product
		s.ClientVersion = pl.Version
		s.RemoteAddress = pl.Address
		s.State = mapState(pl.State)
		if pl.Local != nil {
			remote := !bool(*pl.Local)
			s.IsRemote = &remote
		}
	}
	if m.Session != nil {
		switch strings.ToLower(m.Session.Location) {
		case "lan":
			f := false
			s.IsRemote = &f
		case "wan":
			t := true
			s.IsRemote = &t
		}
	}

	med := selectedMedia(m)
	part := selectedPart(med)
	s.Method = playMethod(part, m.TranscodeSession)
	if part != nil {
		s.Release = providers.ReleaseTags(part.File)
	}
	if s.Method == providers.MethodDirectPlay {
		if med != nil {
			s.Source = streamInfo(med, part)
			// Plex reports the selected session Media for direct play, so it is
			// also the observed delivered stream. Keep a distinct value: callers
			// may enrich source and output independently after this adapter.
			if s.Source != (providers.StreamInfo{}) {
				out := s.Source
				s.Output = &out
			}
		}
	} else if med != nil && s.Method != providers.MethodUnknown {
		out := streamInfo(med, part)
		if t := m.TranscodeSession; t != nil {
			fillFromTranscode(&out, t)
		}
		if out != (providers.StreamInfo{}) {
			s.Output = &out
		}
	}
	if s.Method == providers.MethodTranscode || s.Method == providers.MethodDirectStream {
		s.Transcode = transcodeInfo(part, m.TranscodeSession)
	}
	s.SubtitleBurnIn = burnIn(part, m.TranscodeSession)
	return s
}

func mapState(st string) providers.PlayState {
	switch strings.ToLower(st) {
	case "playing", "buffering":
		// Buffering is reported while the client waits for data during
		// playback; Waywatch has no separate state for it.
		return providers.StatePlaying
	case "paused":
		return providers.StatePaused
	}
	return providers.StateUnknown
}

func selectedMedia(m *metadataDTO) *mediaDTO {
	for i := range m.Media {
		if m.Media[i].Selected != nil && bool(*m.Media[i].Selected) {
			return &m.Media[i]
		}
	}
	if len(m.Media) > 0 {
		return &m.Media[0]
	}
	return nil
}

func selectedPart(med *mediaDTO) *partDTO {
	if med == nil {
		return nil
	}
	for i := range med.Part {
		if med.Part[i].Selected != nil && bool(*med.Part[i].Selected) {
			return &med.Part[i]
		}
	}
	if len(med.Part) > 0 {
		return &med.Part[0]
	}
	return nil
}

// streamOf returns the selected (or first) stream of a type in part.
func streamOf(part *partDTO, typ int64) *streamDTO {
	if part == nil {
		return nil
	}
	var first *streamDTO
	for i := range part.Stream {
		st := &part.Stream[i]
		if int64(st.StreamType) != typ {
			continue
		}
		if st.Selected != nil && bool(*st.Selected) {
			return st
		}
		if first == nil {
			first = st
		}
	}
	return first
}

// playMethod derives Waywatch's method from the Part decision and the
// per-stream decisions:
//
//   - Part decision "directplay": direct play.
//   - Otherwise, if any video or audio stream (or, when streams carry no
//     decision, TranscodeSession's videoDecision/audioDecision) is
//     "transcode": transcode. If they are all "copy": direct stream.
//   - A Part decision of "transcode" without any stream-level decision is
//     reported as unknown rather than guessed.
func playMethod(part *partDTO, t *transcodeDTO) providers.PlayMethod {
	dec := ""
	if part != nil {
		dec = strings.ToLower(part.Decision)
	}
	if dec == "directplay" {
		return providers.MethodDirectPlay
	}
	vd, ad := streamDecisions(part, t)
	switch {
	case vd == "transcode" || ad == "transcode":
		return providers.MethodTranscode
	case vd == "copy" || ad == "copy":
		return providers.MethodDirectStream
	case (vd == "direct" || vd == "") && (ad == "direct" || ad == "") && (vd != "" || ad != "") && t == nil:
		return providers.MethodDirectPlay
	}
	return providers.MethodUnknown
}

// streamDecisions returns normalized video and audio decisions: transcode,
// copy, direct or "" (unknown).
func streamDecisions(part *partDTO, t *transcodeDTO) (string, string) {
	norm := func(s string) string {
		switch strings.ToLower(s) {
		case "transcode":
			return "transcode"
		case "copy":
			return "copy"
		case "directplay", "direct":
			return "direct"
		}
		return ""
	}
	var vd, ad string
	if v := streamOf(part, 1); v != nil {
		vd = norm(v.Decision)
	}
	if a := streamOf(part, 2); a != nil {
		ad = norm(a.Decision)
	}
	if t != nil {
		if vd == "" {
			vd = norm(t.VideoDecision)
		}
		if ad == "" {
			ad = norm(t.AudioDecision)
		}
	}
	return vd, ad
}

func transcodeInfo(part *partDTO, t *transcodeDTO) *providers.TranscodeInfo {
	vd, ad := streamDecisions(part, t)
	ti := &providers.TranscodeInfo{VideoDecision: vd, AudioDecision: ad}
	if t != nil {
		ti.Speed, ti.Progress = transcodeRate(t)
		if bool(t.TranscodeHwRequested) || bool(t.TranscodeHwFullPipeline) || t.TranscodeHwEncoding != "" || t.TranscodeHwDecoding != "" {
			ti.HWAccel = strings.ToLower(firstNonEmpty(t.TranscodeHwEncoding, t.TranscodeHwDecoding))
		}
	}
	if ti.VideoDecision == "" && ti.AudioDecision == "" && ti.Speed == nil && ti.Progress == nil && ti.HWAccel == "" {
		return nil
	}
	return ti
}

// transcodeRate returns the transcoder's speed and progress when reported.
func transcodeRate(t *transcodeDTO) (speed, progress *float64) {
	if t.Speed != nil && *t.Speed > 0 {
		v := float64(*t.Speed)
		speed = &v
	}
	if t.Progress != nil && *t.Progress >= 0 {
		v := float64(*t.Progress)
		progress = &v
	}
	return speed, progress
}

func burnIn(part *partDTO, t *transcodeDTO) *bool {
	if s := streamOf(part, 3); s != nil && s.Decision != "" {
		b := strings.EqualFold(s.Decision, "burn")
		return &b
	}
	if t != nil && t.SubtitleDecision != "" {
		b := strings.EqualFold(t.SubtitleDecision, "burn")
		return &b
	}
	return nil
}

// streamInfo describes a Media and its part's selected streams. Bitrates
// arrive in kbps.
func streamInfo(med *mediaDTO, part *partDTO) providers.StreamInfo {
	si := providers.StreamInfo{
		Container:     med.Container,
		VideoCodec:    med.VideoCodec,
		AudioCodec:    med.AudioCodec,
		Width:         int(med.Width),
		Height:        int(med.Height),
		Bitrate:       int64(med.Bitrate) * 1000,
		AudioChannels: int(med.AudioChannels),
	}
	if part != nil && part.Container != "" {
		si.Container = part.Container
	}
	if v := streamOf(part, 1); v != nil {
		if v.Codec != "" {
			si.VideoCodec = v.Codec
		}
		if v.Width > 0 {
			si.Width = int(v.Width)
		}
		if v.Height > 0 {
			si.Height = int(v.Height)
		}
		if v.FrameRate > 0 {
			si.Framerate = float64(v.FrameRate)
		}
		si.HDR = dynamicRange(v.ColorTrc)
	}
	if a := streamOf(part, 2); a != nil {
		if a.Codec != "" {
			si.AudioCodec = a.Codec
		}
		if a.Channels > 0 {
			si.AudioChannels = int(a.Channels)
		}
	}
	if s := streamOf(part, 3); s != nil {
		si.SubtitleCodec = s.Codec
	}
	if si.Bitrate < 0 {
		si.Bitrate = 0
	}
	return si
}

// fillFromTranscode completes an output description from TranscodeSession.
func fillFromTranscode(si *providers.StreamInfo, t *transcodeDTO) {
	if si.Container == "" {
		si.Container = t.Container
	}
	if si.VideoCodec == "" {
		si.VideoCodec = t.VideoCodec
	}
	if si.AudioCodec == "" {
		si.AudioCodec = t.AudioCodec
	}
	if si.Width == 0 {
		si.Width = int(t.Width)
	}
	if si.Height == 0 {
		si.Height = int(t.Height)
	}
	if si.AudioChannels == 0 {
		si.AudioChannels = int(t.AudioChannels)
	}
}

// dynamicRange maps the video stream's transfer characteristics: PQ is HDR10
// (or Dolby Vision, which Plex does not distinguish here), HLG is HLG, the
// SDR transfer functions are SDR, anything else is unknown.
func dynamicRange(trc string) string {
	switch strings.ToLower(trc) {
	case "smpte2084":
		return "HDR10"
	case "arib-std-b67":
		return "HLG"
	case "bt709", "bt470bg", "smpte170m", "bt601", "iec61966-2-1":
		return "SDR"
	}
	return ""
}

// mapItem maps Plex metadata to a MediaItem.
func mapItem(m *metadataDTO) providers.MediaItem {
	it := providers.MediaItem{
		ID:         string(m.RatingKey),
		Type:       itemType(m.Type, m.Subtype, bool(m.Live)),
		Title:      m.Title,
		DurationMS: int64(m.Duration),
		LibraryID:  string(m.LibrarySectionID),
	}
	if it.DurationMS < 0 {
		it.DurationMS = 0
	}
	if m.Year != nil && *m.Year > 0 {
		y := int(*m.Year)
		it.Year = &y
	}
	if m.AddedAt > 0 {
		it.AddedAt = time.Unix(int64(m.AddedAt), 0).UTC()
	}
	switch it.Type {
	case providers.ItemEpisode:
		it.SeriesTitle = m.GrandparentTitle
		if m.ParentIndex != nil {
			v := int(*m.ParentIndex)
			it.SeasonNumber = &v
		}
		if m.Index != nil {
			v := int(*m.Index)
			it.EpisodeNumber = &v
		}
	case providers.ItemTrack:
		it.SeriesTitle = m.GrandparentTitle // the artist
	}
	switch {
	case it.Type == providers.ItemEpisode && m.GrandparentRatingKey != "":
		it.ImageItemID = string(m.GrandparentRatingKey)
	case it.Type == providers.ItemTrack && m.ParentRatingKey != "":
		it.ImageItemID = string(m.ParentRatingKey) // the album
	case m.Thumb != "" || m.Art != "":
		it.ImageItemID = it.ID
	}
	return it
}

// itemType maps Plex metadata types (API Info, List of Metadata Types).
func itemType(typ, subtype string, live bool) providers.ItemType {
	if live {
		return providers.ItemLiveTV
	}
	switch strings.ToLower(typ) {
	case "movie":
		if strings.EqualFold(subtype, "clip") {
			return providers.ItemVideo
		}
		return providers.ItemMovie
	case "episode":
		return providers.ItemEpisode
	case "track":
		if strings.EqualFold(subtype, "podcast") {
			return providers.ItemOther
		}
		return providers.ItemTrack
	case "clip", "trailer":
		return providers.ItemVideo
	}
	return providers.ItemOther
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
