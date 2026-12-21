package diagnostics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/rollups"
)

// Transcode insights: a ranked answer to "why are we transcoding and what
// could we change?". It reads finished plays whose play_method is
// transcode, groups them into causes (client, kind of conversion, the
// reason in words, the source format), and attaches a recommendation only
// when the counts support it. Everything is derived from the plays table.
// Nothing is measured: server load is an estimate from watched time, the
// kind of conversion and the source resolution.

// Insight limits.
const (
	// maxInsightPlays caps the transcode plays read; the newest are kept.
	maxInsightPlays = 50000
	// minCausePlays is the fewest plays a cause needs before a
	// recommendation is made for it.
	minCausePlays = 3
	maxCauses     = 50
)

// Kinds of conversion a cause can be.
const (
	KindVideo     = "video"
	KindAudio     = "audio"
	KindSubtitle  = "subtitles"
	KindBitrate   = "bitrate"
	KindContainer = "container"
	KindUnknown   = "unspecified"
)

var kindLabels = map[string]string{
	KindVideo: "Video", KindAudio: "Audio", KindSubtitle: "Burned-in subtitles",
	KindBitrate: "Bitrate limit", KindContainer: "Container", KindUnknown: "Not specified",
}

// InsightSummary are the headline numbers of the range.
type InsightSummary struct {
	Plays             int     `json:"plays"`
	TranscodePlays    int     `json:"transcode_plays"`
	TranscodeShare    float64 `json:"transcode_share"` // 0..1 of finished plays
	TranscodeHours    float64 `json:"transcode_hours"`
	WithReasons       int     `json:"with_reasons"`
	WithoutReasons    int     `json:"without_reasons"`
	Truncated         bool    `json:"truncated"`
	LoadWeightedHours float64 `json:"load_weighted_hours"`
}

// InsightDay is one UTC day of the share-over-time series.
type InsightDay struct {
	Day            string  `json:"day"` // YYYY-MM-DD (UTC)
	Plays          int     `json:"plays"`
	TranscodePlays int     `json:"transcode_plays"`
	TranscodeHours float64 `json:"transcode_hours"`
}

// InsightReason is one reason in words with its play count.
type InsightReason struct {
	Code  string  `json:"code"`
	Label string  `json:"label"`
	Plays int     `json:"plays"`
	Hours float64 `json:"hours"`
}

// Recommendation is advice attached to a cause. It is phrased as likely and
// carries the counts it rests on.
type Recommendation struct {
	Code       string     `json:"code"`
	Confidence string     `json:"confidence"` // confirmed, likely, suspected
	Text       string     `json:"text"`
	Caveat     string     `json:"caveat,omitempty"`
	Evidence   []Evidence `json:"evidence"`
}

// InsightCause is one group of transcodes with a common explanation.
type InsightCause struct {
	ID             string          `json:"id"`
	Client         string          `json:"client"`
	Kind           string          `json:"kind"`
	KindLabel      string          `json:"kind_label"`
	Reasons        []string        `json:"reasons"` // in words; empty when the server gave none
	ReasonsKnown   bool            `json:"reasons_known"`
	Source         string          `json:"source"` // source codec or container
	Plays          int             `json:"plays"`
	Hours          float64         `json:"hours"`
	Users          int             `json:"users"`
	LoadShare      float64         `json:"load_share"` // estimated, 0..1 of all transcode load
	AvoidableHours float64         `json:"avoidable_hours"`
	ExamplePlayIDs []int64         `json:"example_play_ids"`
	Recommendation *Recommendation `json:"recommendation,omitempty"`
}

// InsightWhatIf says what fixing the top cause would likely save.
type InsightWhatIf struct {
	CauseID        string  `json:"cause_id"`
	Description    string  `json:"description"`
	HoursAvoided   float64 `json:"hours_avoided"`
	PlaysAvoided   int     `json:"plays_avoided"`
	ShareOfHours   float64 `json:"share_of_transcode_hours"`
	LoadShare      float64 `json:"load_share"`
	UpperBoundText string  `json:"note"`
}

// Insights is the transcode insights report.
type Insights struct {
	From    int64           `json:"from"`
	To      int64           `json:"to"`
	Summary InsightSummary  `json:"summary"`
	Series  []InsightDay    `json:"series"`
	Reasons []InsightReason `json:"reasons"`
	Causes  []InsightCause  `json:"causes"`
	WhatIf  *InsightWhatIf  `json:"what_if,omitempty"`
	Caveats []string        `json:"caveats"`
}

// InsightsFilter selects plays.
type InsightsFilter struct {
	From, To int64
	ServerID int64
	Scope    []int64
}

type tPlay struct {
	id             int64
	client         string
	user           string
	reasons        []string
	vdec, adec     string
	container      string
	vcodec, acodec string
	hdr            string
	height         sql.NullInt64
	subCodec       string
	burn           sql.NullBool
	srcBitrate     sql.NullInt64
	strBitrate     sql.NullInt64
	watchedMS      int64
}

// Insights builds the report for a range.
func (s *Service) Insights(ctx context.Context, f InsightsFilter) (*Insights, error) {
	where := "started_at>=? AND started_at<? AND state='ended'"
	args := []any{f.From, f.To}
	if f.ServerID > 0 {
		where, args = where+" AND server_id=?", append(args, f.ServerID)
	}
	if f.Scope != nil {
		w, a := inScope("server_id", f.Scope)
		where, args = where+" AND "+w, append(args, a...)
	}
	out := &Insights{From: f.From, To: f.To, Series: []InsightDay{}, Reasons: []InsightReason{}, Causes: []InsightCause{}, Caveats: []string{}}

	// Totals per UTC day and method from the covering index
	// plays_ended_stats (docs/performance.md); no row of plays is read.
	days := map[string]*InsightDay{}
	rows, err := s.db.R.QueryContext(ctx, `SELECT started_at/86400000, play_method='transcode', COUNT(*), COALESCE(SUM(watched_ms),0)
		FROM plays WHERE `+where+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var day int64
		var isT bool
		var n, ms int64
		if err := rows.Scan(&day, &isT, &n, &ms); err != nil {
			rows.Close()
			return nil, err
		}
		key := time.UnixMilli(day * 86400000).UTC().Format("2006-01-02")
		d := days[key]
		if d == nil {
			d = &InsightDay{Day: key}
			days[key] = d
		}
		d.Plays += int(n)
		if isT {
			d.TranscodePlays += int(n)
			d.TranscodeHours += hours(ms)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, d := range days {
		out.Summary.Plays += d.Plays
		out.Series = append(out.Series, *d)
	}
	slices.SortFunc(out.Series, func(a, b InsightDay) int { return cmp.Compare(a.Day, b.Day) })

	// The transcode plays themselves, via plays_ended_method
	// (play_method, started_at) WHERE state='ended'.
	rows, err = s.db.R.QueryContext(ctx, `SELECT id, client, COALESCE(CAST(media_user_id AS TEXT), 'n:'||user_name), transcode_reasons,
		video_decision, audio_decision, container, source_video_codec, source_audio_codec, source_hdr, source_height,
		subtitle_codec, subtitle_burn_in, source_bitrate, stream_bitrate, watched_ms
		FROM plays WHERE play_method='transcode' AND `+where+` ORDER BY started_at DESC LIMIT ?`, append(args, maxInsightPlays+1)...)
	if err != nil {
		return nil, err
	}
	var list []tPlay
	for rows.Next() {
		var p tPlay
		var raw string
		if err := rows.Scan(&p.id, &p.client, &p.user, &raw, &p.vdec, &p.adec, &p.container, &p.vcodec, &p.acodec, &p.hdr, &p.height,
			&p.subCodec, &p.burn, &p.srcBitrate, &p.strBitrate, &p.watchedMS); err != nil {
			rows.Close()
			return nil, err
		}
		p.reasons = rollups.TranscodeReasons(raw)
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(list) > maxInsightPlays {
		list, out.Summary.Truncated = list[:maxInsightPlays], true
	}
	buildInsights(out, list)
	return out, nil
}

func hours(ms int64) float64 { return float64(ms) / 3600000 }

type causeAcc struct {
	c       InsightCause
	users   map[string]struct{}
	weight  float64
	plays   []*tPlay
	avoidMS int64
	avoidN  int
	ms      int64
	// counts used by recommendations
	nReason, nHDR, nBurn, nLimitLower int
	subCodecs                         map[string]int
}

// loadWeight is a relative cost of converting one hour of a play: a full
// video transcode counts 1 at 1080p (scaled by pixels, 0.25 to 4), an
// audio-only conversion 0.1. It is a rough proxy, not a measurement.
func loadWeight(p *tPlay, kind string) float64 {
	if kind == KindAudio {
		return 0.1
	}
	f := 1.0
	if p.height.Valid && p.height.Int64 > 0 {
		f = min(4, max(0.25, float64(p.height.Int64)/1080*float64(p.height.Int64)/1080))
	}
	return f
}

func buildInsights(out *Insights, list []tPlay) {
	sum := &out.Summary
	reasonAcc := map[string]*InsightReason{}
	acc := map[string]*causeAcc{}
	var totalWeight float64
	for i := range list {
		p := &list[i]
		sum.TranscodePlays++
		h := hours(p.watchedMS)
		sum.TranscodeHours += h
		kinds := playKinds(p)
		kind := kinds[0]
		known := len(p.reasons) > 0
		if known {
			sum.WithReasons++
		} else {
			sum.WithoutReasons++
		}
		seen := map[string]bool{}
		for _, code := range p.reasons {
			lc := strings.ToLower(strings.TrimSpace(code))
			if lc == "" || seen[lc] {
				continue
			}
			seen[lc] = true
			r := reasonAcc[lc]
			if r == nil {
				r = &InsightReason{Code: code, Label: ReasonWords(code)}
				reasonAcc[lc] = r
			}
			r.Plays++
			r.Hours += h
		}
		w := loadWeight(p, kind) * h
		totalWeight += w
		labels := reasonLabels(p.reasons, kind)
		source := sourceFor(p, kind)
		key := strings.Join([]string{strings.ToLower(p.client), kind, strings.Join(labels, "+"), strings.ToLower(source)}, "|")
		a := acc[key]
		if a == nil {
			a = &causeAcc{users: map[string]struct{}{}, subCodecs: map[string]int{}}
			a.c = InsightCause{ID: fmt.Sprintf("c%d", len(acc)+1), Client: clientName(p.client), Kind: kind, KindLabel: kindLabels[kind],
				Reasons: labels, ReasonsKnown: known, Source: source}
			acc[key] = a
		}
		a.c.Plays++
		a.ms += p.watchedMS
		a.weight += w
		a.users[p.user] = struct{}{}
		a.plays = append(a.plays, p)
		if len(a.c.ExamplePlayIDs) < 5 {
			a.c.ExamplePlayIDs = append(a.c.ExamplePlayIDs, p.id)
		}
		if len(kinds) == 1 {
			a.avoidMS += p.watchedMS
			a.avoidN++
		}
		if known {
			a.nReason++
		}
		if p.hdr != "" && !strings.EqualFold(p.hdr, "sdr") {
			a.nHDR++
		}
		if p.burn.Valid && p.burn.Bool {
			a.nBurn++
		}
		if p.srcBitrate.Valid && p.strBitrate.Valid && p.srcBitrate.Int64 > 0 && p.strBitrate.Int64 < p.srcBitrate.Int64*8/10 {
			a.nLimitLower++
		}
		if p.subCodec != "" {
			a.subCodecs[strings.ToLower(p.subCodec)]++
		}
	}
	if sum.Plays > 0 {
		sum.TranscodeShare = float64(sum.TranscodePlays) / float64(sum.Plays)
	}
	sum.LoadWeightedHours = totalWeight

	for _, r := range reasonAcc {
		out.Reasons = append(out.Reasons, *r)
	}
	slices.SortFunc(out.Reasons, func(a, b InsightReason) int {
		return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(b.Hours, a.Hours), cmp.Compare(a.Label, b.Label))
	})
	if len(out.Reasons) > 15 {
		out.Reasons = out.Reasons[:15]
	}

	causes := make([]*causeAcc, 0, len(acc))
	for _, a := range acc {
		a.c.Hours = hours(a.ms)
		a.c.Users = len(a.users)
		a.c.AvoidableHours = hours(a.avoidMS)
		if totalWeight > 0 {
			a.c.LoadShare = a.weight / totalWeight
		}
		a.c.Recommendation = recommend(a)
		causes = append(causes, a)
	}
	slices.SortFunc(causes, func(a, b *causeAcc) int {
		return cmp.Or(cmp.Compare(b.c.Hours, a.c.Hours), cmp.Compare(b.c.Plays, a.c.Plays), cmp.Compare(a.c.Client, b.c.Client), cmp.Compare(a.c.Source, b.c.Source))
	})
	if len(causes) > maxCauses {
		causes = causes[:maxCauses]
	}
	for i, a := range causes {
		a.c.ID = fmt.Sprintf("c%d", i+1)
		out.Causes = append(out.Causes, a.c)
	}
	if len(causes) > 0 && sum.TranscodeHours > 0 {
		t := causes[0]
		wi := &InsightWhatIf{CauseID: t.c.ID, HoursAvoided: t.c.AvoidableHours, PlaysAvoided: t.avoidN, LoadShare: t.c.LoadShare,
			Description: fmt.Sprintf("%s on %s", t.c.KindLabel, t.c.Client)}
		wi.ShareOfHours = wi.HoursAvoided / sum.TranscodeHours
		wi.UpperBoundText = fmt.Sprintf("Counts only plays whose reasons all belong to this cause (%d of %d plays, %.1f of %.1f h); "+
			"the rest would still need another conversion. It assumes the plays would then direct play or direct stream.",
			t.avoidN, t.c.Plays, t.c.AvoidableHours, t.c.Hours)
		out.WhatIf = wi
	}
	if sum.TranscodePlays > 0 && sum.WithoutReasons > 0 {
		out.Caveats = append(out.Caveats, fmt.Sprintf("%d of %d transcodes have no reason codes. Plex reports decisions only (video, audio, subtitle), never why, "+
			"so for those plays the cause is inferred from which streams were converted and the source format. Those inferences are labelled likely.",
			sum.WithoutReasons, sum.TranscodePlays))
	}
	if sum.Truncated {
		out.Caveats = append(out.Caveats, fmt.Sprintf("Only the newest %d transcodes in the range were analysed.", maxInsightPlays))
	}
	out.Caveats = append(out.Caveats,
		"Server load is estimated from watched time, the kind of conversion and the source resolution. It is not measured CPU or GPU use.",
		"Only plays the server reports as a transcode are counted. A Jellyfin or Emby play that only re-encodes its audio is reported as a direct stream and is not included.")
}

func clientName(s string) string {
	if strings.TrimSpace(s) == "" {
		return "Unknown client"
	}
	return s
}

// playKinds returns the kinds of conversion a play shows, the primary one
// first. Reason codes decide when present; otherwise the stream decisions.
func playKinds(p *tPlay) []string {
	set := map[string]bool{}
	for _, c := range p.reasons {
		switch ReasonClass(c) {
		case rcSubtitle:
			set[KindSubtitle] = true
		case rcBitrate:
			set[KindBitrate] = true
		case rcCodec:
			lc := strings.ToLower(c)
			switch {
			case strings.Contains(lc, "container"):
				set[KindContainer] = true
			case strings.Contains(lc, "audio"):
				set[KindAudio] = true
			default:
				set[KindVideo] = true
			}
		}
	}
	if p.burn.Valid && p.burn.Bool {
		set[KindSubtitle] = true
	}
	if len(set) == 0 {
		switch {
		case p.vdec == "transcode":
			set[KindVideo] = true
		case p.adec == "transcode":
			set[KindAudio] = true
		default:
			set[KindUnknown] = true
		}
	}
	var out []string
	for _, k := range []string{KindSubtitle, KindBitrate, KindVideo, KindAudio, KindContainer, KindUnknown} {
		if set[k] {
			out = append(out, k)
		}
	}
	return out
}

// reasonLabels returns the sorted, de-duplicated words of the play's reasons
// that belong to the given kind.
func reasonLabels(codes []string, kind string) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range codes {
		if !reasonInKind(c, kind) {
			continue
		}
		w := ReasonWords(c)
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return out
}

func reasonInKind(code, kind string) bool {
	ks := (&tPlay{reasons: []string{code}}).kinds()
	return slices.Contains(ks, kind) || slices.Contains(ks, KindUnknown)
}

func (p *tPlay) kinds() []string {
	q := *p
	q.burn = sql.NullBool{}
	q.vdec, q.adec = "", ""
	return playKinds(&q)
}

// sourceFor names the source property a cause is about.
func sourceFor(p *tPlay, kind string) string {
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	switch kind {
	case KindAudio:
		return norm(p.acodec)
	case KindSubtitle:
		if p.subCodec != "" {
			return norm(p.subCodec)
		}
		return norm(p.vcodec)
	case KindContainer:
		return norm(strings.Split(p.container, ",")[0])
	default:
		return norm(p.vcodec)
	}
}

// ---------------------------------------------------------------- recommendations

func evid(label, value string) Evidence { return Evidence{Label: label, Value: value, Source: "play"} }

// recommend returns advice for a cause, or nil when the counts do not
// support any. It never states a cause as certain.
func recommend(a *causeAcc) *Recommendation {
	c := &a.c
	if c.Plays < minCausePlays {
		return nil
	}
	conf := Likely
	if a.nReason == c.Plays {
		conf = Confirmed
	}
	what := fmt.Sprintf("%d plays (%.1f h) by %d user(s) on %s", c.Plays, c.Hours, c.Users, c.Client)
	ev := []Evidence{evid("Plays in this cause", fmt.Sprint(c.Plays)), evid("Users affected", fmt.Sprint(c.Users)),
		evid("Plays with server-reported reasons", fmt.Sprintf("%d of %d", a.nReason, c.Plays))}
	if len(c.Reasons) > 0 {
		ev = append(ev, Evidence{Label: "Reported reasons", Value: strings.Join(c.Reasons, "; "), Source: "reason_code"})
	}
	if c.Source != "" {
		ev = append(ev, evid("Source", c.Source))
	}
	caveat := ""
	if conf == Likely {
		caveat = "The server did not report reasons for every play (Plex gives decisions only), so this is inferred from which streams were converted."
	}
	mk := func(code, text string) *Recommendation {
		return &Recommendation{Code: code, Confidence: conf, Text: text, Caveat: caveat, Evidence: ev}
	}
	src := c.Source
	switch c.Kind {
	case KindAudio:
		if isHDAudio(src) {
			return mk("audio_hd_codec", fmt.Sprintf("%s likely transcode audio because %s does not play %s. Adding an AC3/EAC3 fallback audio track, or changing the client's audio passthrough or "+
				"supported-codec setting, would likely avoid these conversions.", what, c.Client, strings.ToUpper(src)))
		}
		if src != "" {
			return mk("audio_codec", fmt.Sprintf("%s likely transcode %s audio. Check whether the client's audio codec or channel settings can be widened, or add a more compatible audio track.", what, strings.ToUpper(src)))
		}
	case KindSubtitle:
		sc := topKey(a.subCodecs)
		switch {
		case isImageSub(sc):
			return mk("subtitle_image", fmt.Sprintf("%s likely burn in image-based subtitles (%s). Switching the client's subtitle mode, or converting these subtitles to SRT, would likely avoid the video transcode.", what, strings.ToUpper(sc)))
		case sc != "":
			return mk("subtitle_text", fmt.Sprintf("%s burn in %s subtitles. The client may not render this format; a different subtitle track or an SRT conversion would likely avoid it.", what, strings.ToUpper(sc)))
		}
		return mk("subtitle_burn_in", fmt.Sprintf("%s likely burn in subtitles. Changing the client's subtitle mode or choosing text-based subtitles would likely avoid the video transcode.", what))
	case KindBitrate:
		return mk("bitrate_limit", fmt.Sprintf("%s were limited by a bitrate cap, set either on the server or in the client's quality setting (%d of these streams ran at under 80%% of the source bitrate). "+
			"Raising or removing the limit would likely avoid them.", what, a.nLimitLower))
	case KindContainer:
		return mk("container", fmt.Sprintf("%s were converted because %s likely does not support the %s container. Remuxing those files to MP4 or MKV, or using a client that supports it, would likely avoid this.", what, c.Client, strings.ToUpper(src)))
	case KindVideo:
		if isHEVCFamily(src) && (a.nHDR > 0 || mentions(c.Reasons, "bit depth", "dynamic range", "codec")) {
			return mk("video_hevc", fmt.Sprintf("%s likely transcode %s video (%d with HDR or 10-bit signalling) because %s may not support it. Check the client's HEVC/HDR support and its "+
				"quality settings, or keep an H.264 version of the titles viewers on this client watch.", what, strings.ToUpper(src), a.nHDR, c.Client))
		}
		if src != "" && c.ReasonsKnown {
			return mk("video_codec", fmt.Sprintf("%s transcode %s video; the server reported the client's support as the cause. An H.264 version of those titles, or a client that supports %s, would likely avoid it.", what, strings.ToUpper(src), strings.ToUpper(src)))
		}
		if src != "" {
			return mk("video_inferred", fmt.Sprintf("%s transcode %s video. The server did not say why. Common causes are an unsupported codec or HDR format, or a client quality limit; check the client's settings.", what, strings.ToUpper(src)))
		}
	}
	return nil
}

func topKey(m map[string]int) string {
	best, n := "", 0
	for k, v := range m {
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	return best
}

func isHDAudio(c string) bool {
	return slices.Contains([]string{"truehd", "dts", "dts-hd", "dtshd", "dca", "dts-hd ma", "dts_hd_ma", "dtshd_ma", "mlp"}, c) || strings.HasPrefix(c, "dts")
}
func isImageSub(c string) bool {
	return slices.Contains([]string{"pgs", "pgssub", "hdmv_pgs_subtitle", "dvdsub", "dvd_subtitle", "vobsub", "dvb_subtitle", "dvbsub"}, c)
}
func isHEVCFamily(c string) bool {
	return slices.Contains([]string{"hevc", "h265", "h.265", "av1"}, c)
}
func mentions(labels []string, subs ...string) bool {
	for _, l := range labels {
		for _, s := range subs {
			if strings.Contains(strings.ToLower(l), s) {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- reasons in words

var reasonWords = map[string]string{
	"containernotsupported": "the client does not support the file's container", "container_unsupported": "the client does not support the file's container",
	"videocodecnotsupported": "the client does not support the video codec", "video_codec_unsupported": "the client does not support the video codec",
	"audiocodecnotsupported": "the client does not support the audio codec", "audio_codec_unsupported": "the client does not support the audio codec",
	"videoprofilenotsupported": "the client does not support the video profile", "videolevelnotsupported": "the client does not support the video level",
	"videoresolutionnotsupported": "the video resolution is too high for the client", "resolution_limit": "the video resolution is above a limit",
	"videobitdepthnotsupported": "the client does not support the video bit depth", "videoframeratenotsupported": "the client does not support the frame rate",
	"videorangetypenotsupported": "the client does not support the HDR format", "videorangenotsupported": "the client does not support the HDR format",
	"dynamic_range_unsupported": "the client does not support the HDR format", "refframesnotsupported": "the client does not support the reference frame count",
	"anamorphicvideonotsupported": "the client does not support anamorphic video", "interlacedvideonotsupported": "the client does not support interlaced video",
	"audiochannelsnotsupported": "the client does not support the audio channel layout", "audio_channels_unsupported": "the client does not support the audio channel layout",
	"audioprofilenotsupported": "the client does not support the audio profile", "audiosampleratenotsupported": "the client does not support the audio sample rate",
	"audiobitdepthnotsupported": "the client does not support the audio bit depth", "secondaryaudionotsupported": "the client does not support the secondary audio track",
	"containerbitrateexceedslimit": "the bitrate is above the limit", "videobitratenotsupported": "the video bitrate is above the limit",
	"audiobitratenotsupported": "the audio bitrate is above the limit", "bandwidth_limit": "a bandwidth limit applies", "bandwidth_cap": "a bandwidth limit applies",
	"server_bitrate_limit":      "the server's bitrate limit applies",
	"subtitlecodecnotsupported": "the client cannot show the subtitle format, so it is burned in", "subtitlecontentoptionsenabled": "subtitles are burned in",
	"subtitle_burn_in": "subtitles are burned in", "subtitle_unsupported": "the client cannot show the subtitle format, so it is burned in",
	"directplayerror": "direct play failed", "direct_play_failed": "direct play failed",
	"quality_selected": "a lower quality was chosen", "audio_track_selection": "the chosen audio track needed conversion",
	"buffering": "the stream was adapted for buffering", "device_workaround": "a device workaround applies",
	"unknownvideostreaminfo": "the video stream properties were unreadable", "unknownaudiostreaminfo": "the audio stream properties were unreadable",
	"video_capability_unconfirmed": "the client's video support was not confirmed",
}

// ReasonWords turns a provider transcode reason code into words. Unknown
// codes are split into words rather than hidden.
func ReasonWords(code string) string {
	lc := strings.ToLower(strings.TrimSpace(code))
	if w, ok := reasonWords[lc]; ok {
		return w
	}
	var b strings.Builder
	prev := ' '
	for _, r := range strings.TrimSpace(code) {
		switch {
		case r == '_' || r == '-':
			b.WriteByte(' ')
		case r >= 'A' && r <= 'Z' && prev >= 'a' && prev <= 'z':
			b.WriteByte(' ')
			b.WriteRune(r + 32)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		default:
			b.WriteRune(r)
		}
		prev = r
	}
	if b.Len() == 0 {
		return "unspecified reason"
	}
	return b.String()
}
