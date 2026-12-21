package notify

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// streamParts are the plain-language facts about how a stream reaches the
// client. They feed the transcode and playback notifications.
type streamParts struct {
	Video     string // "Video: transcoding H.264 1080p to H.264 720p"
	Audio     string // "Audio: transcoding EAC3 5.1 to AAC 2.0"
	Subtitles string // "Subtitles: burned into the video"
	Container string // "Container: mkv to ts"
	Hardware  string // "Hardware: vaapi" or "Hardware: software"
	Speed     string // "Speed: 0.8x realtime (too slow to keep up)"
	Why       string // "audio codec not supported, subtitle codec not supported"
	Reasons   []any
}

var reasonText = map[string]string{
	"containernotsupported":        "container not supported by the client",
	"videocodecnotsupported":       "video codec not supported by the client",
	"audiocodecnotsupported":       "audio codec not supported by the client",
	"subtitlecodecnotsupported":    "subtitle format not supported by the client",
	"audiochannelsnotsupported":    "audio channel layout not supported",
	"audiobitratenotsupported":     "audio bitrate too high for the client",
	"audiosampleratenotsupported":  "audio sample rate not supported",
	"audiobitdepthnotsupported":    "audio bit depth not supported",
	"audioprofilenotsupported":     "audio profile not supported",
	"videoprofilenotsupported":     "video profile not supported",
	"videolevelnotsupported":       "video level not supported",
	"videobitdepthnotsupported":    "video bit depth not supported (10-bit on an 8-bit client)",
	"videoframeratenotsupported":   "video frame rate not supported",
	"videoresolutionnotsupported":  "video resolution too high for the client",
	"videobitratenotsupported":     "video bitrate too high for the client",
	"videorangetypenotsupported":   "HDR format not supported (tone mapping needed)",
	"anamorphicvideonotsupported":  "anamorphic video not supported",
	"interlacedvideonotsupported":  "interlaced video not supported",
	"refframesnotsupported":        "reference frame count not supported",
	"containerbitrateexceedslimit": "stream bitrate is over the quality limit",
	"secondaryaudionotsupported":   "secondary audio track not supported",
	"directplayerror":              "direct play failed on the client",
	"unknownvideostreaminfo":       "video stream could not be read",
	"unknownaudiostreaminfo":       "audio stream could not be read",
	"videocodectagnotsupported":    "video codec tag not supported",
	"audioisexternal":              "audio comes from an external file",
}

var camelSplit = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// humanReason turns a provider reason code into words.
func humanReason(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	if t, ok := reasonText[strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(code))]; ok {
		return t
	}
	s := camelSplit.ReplaceAllString(code, "$1 $2")
	s = strings.NewReplacer("_", " ", "-", " ").Replace(s)
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	return s
}

func codecName(c string) string {
	c = strings.TrimSpace(c)
	switch strings.ToLower(c) {
	case "":
		return ""
	case "h264", "avc":
		return "H.264"
	case "hevc", "h265":
		return "HEVC"
	case "av1":
		return "AV1"
	case "vp9":
		return "VP9"
	case "mpeg2video":
		return "MPEG-2"
	case "eac3":
		return "EAC3"
	case "ac3":
		return "AC3"
	case "truehd":
		return "TrueHD"
	case "dts":
		return "DTS"
	case "aac":
		return "AAC"
	case "flac":
		return "FLAC"
	case "opus":
		return "Opus"
	case "mp3":
		return "MP3"
	}
	return strings.ToUpper(c)
}

func channelsName(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "mono"
	case 2:
		return "stereo"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%dch", n)
}

func resolution(h int) string {
	switch {
	case h <= 0:
		return ""
	case h >= 2000:
		return "4K"
	default:
		return fmt.Sprintf("%dp", h)
	}
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func isTranscode(d string) bool { return strings.EqualFold(d, "transcode") }

// explainStream describes a session's streams in plain language. Parts the
// server does not report are left empty rather than guessed.
func explainStream(s providers.Session) streamParts {
	var p streamParts
	src := s.Source
	var out providers.StreamInfo
	if s.Output != nil {
		out = *s.Output
	}
	var vd, ad string
	if s.Transcode != nil {
		vd, ad = strings.ToLower(s.Transcode.VideoDecision), strings.ToLower(s.Transcode.AudioDecision)
		for _, r := range s.Transcode.Reasons {
			if h := humanReason(r); h != "" {
				p.Reasons = append(p.Reasons, h)
			}
		}
	}
	// Infer a decision from codecs when the server gave none.
	if vd == "" && out.VideoCodec != "" && src.VideoCodec != "" {
		if strings.EqualFold(out.VideoCodec, src.VideoCodec) {
			vd = "direct"
		} else {
			vd = "transcode"
		}
	}
	if ad == "" && out.AudioCodec != "" && src.AudioCodec != "" {
		if strings.EqualFold(out.AudioCodec, src.AudioCodec) && (out.AudioChannels == 0 || src.AudioChannels == 0 || out.AudioChannels == src.AudioChannels) {
			ad = "direct"
		} else {
			ad = "transcode"
		}
	}

	srcV := join(codecName(src.VideoCodec), resolution(src.Height), hdrName(src.HDR))
	outV := join(codecName(out.VideoCodec), resolution(out.Height), hdrName(out.HDR))
	srcA := join(codecName(src.AudioCodec), channelsName(src.AudioChannels))
	outA := join(codecName(out.AudioCodec), channelsName(out.AudioChannels))

	switch {
	case isTranscode(vd):
		p.Video = "Video: transcoding " + orUnknown(srcV)
		if outV != "" && outV != srcV {
			p.Video += " to " + outV
		}
	case vd == "copy":
		p.Video = "Video: copied without re-encoding" + suffix(srcV)
	case vd == "direct" || vd == "directplay":
		p.Video = "Video: untouched" + suffix(srcV)
	}
	switch {
	case isTranscode(ad):
		p.Audio = "Audio: transcoding " + orUnknown(srcA)
		if outA != "" && outA != srcA {
			p.Audio += " to " + outA
		}
	case ad == "copy":
		p.Audio = "Audio: copied without re-encoding" + suffix(srcA)
	case ad == "direct" || ad == "directplay":
		p.Audio = "Audio: untouched" + suffix(srcA)
	}
	// A video-only or audio-only transcode is the most useful thing to say, so
	// if one side is known to pass through, make that explicit.
	if p.Video != "" && p.Audio == "" && s.Method == providers.MethodTranscode && isTranscode(vd) {
		p.Audio = "Audio: not re-encoded"
	}
	if p.Audio != "" && p.Video == "" && s.Method == providers.MethodTranscode && isTranscode(ad) {
		p.Video = "Video: not re-encoded"
	}

	if s.SubtitleBurnIn != nil && *s.SubtitleBurnIn {
		p.Subtitles = "Subtitles: burned into the video (forces a video transcode)"
	} else if src.SubtitleCodec != "" && (isTranscode(vd) || isTranscode(ad)) {
		p.Subtitles = "Subtitles: " + codecName(src.SubtitleCodec)
	}
	if src.Container != "" && out.Container != "" && !strings.EqualFold(src.Container, out.Container) {
		p.Container = fmt.Sprintf("Container: %s to %s", strings.ToLower(src.Container), strings.ToLower(out.Container))
	}
	if t := s.Transcode; t != nil {
		if t.HWAccel != "" {
			p.Hardware = "Hardware: " + t.HWAccel
		} else if isTranscode(vd) {
			p.Hardware = "Hardware: software encoding"
		}
		if t.Speed != nil {
			sp := *t.Speed
			note := ""
			switch {
			case sp < 1:
				note = " (too slow to keep up, expect buffering)"
			case sp < 1.3:
				note = " (barely keeping up)"
			}
			p.Speed = fmt.Sprintf("Speed: %.1fx realtime%s", sp, note)
		}
	}
	if len(p.Reasons) > 0 {
		strs := make([]string, len(p.Reasons))
		for i, r := range p.Reasons {
			strs[i] = r.(string)
		}
		p.Why = strings.Join(strs, "; ")
	} else if s.SubtitleBurnIn != nil && *s.SubtitleBurnIn {
		p.Why = "subtitles are burned in"
	}
	return p
}

func hdrName(h string) string {
	if strings.EqualFold(h, "SDR") {
		return ""
	}
	return h
}

func orUnknown(s string) string {
	if s == "" {
		return "stream"
	}
	return s
}

func suffix(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// lines is the stream detail as separate lines, empty ones dropped.
func (p streamParts) lines() []string {
	var out []string
	for _, l := range []string{p.Video, p.Audio, p.Subtitles, p.Container, p.Hardware, p.Speed} {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// fields adds the detail to a template field map.
func (p streamParts) fields(m map[string]any) {
	// Always set, so a custom template can test {{if .Why}} on any event.
	set := func(k, v string) { m[k] = v }
	set("Video", p.Video)
	set("Audio", p.Audio)
	set("Subtitles", p.Subtitles)
	set("Container", p.Container)
	set("Hardware", p.Hardware)
	set("Speed", p.Speed)
	set("Why", p.Why)
	if p.Reasons == nil {
		p.Reasons = []any{}
	}
	m["Reasons"] = p.Reasons
	set("Detail", strings.Join(p.lines(), "\n"))
}

// ------------------------------------------------------------ Discord fields

func fstr(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func methodName(m string) string {
	switch m {
	case "direct_play":
		return "Direct play"
	case "direct_stream":
		return "Direct stream"
	case "transcode":
		return "Transcode"
	}
	return ""
}

// defaultFields are the embed fields shown when a rule sets none of its own.
// When trimDescription is true, the description is cut to its summary line for
// triggers whose per-session detail moves into fields.
func (r *renderer) defaultFields(e *discordEmbed, trimDescription bool) []discordField {
	f := r.ev.Fields
	var out []discordField
	add := func(name, value string, inline bool) {
		value = strings.TrimSpace(value)
		if value == "" || len(out) >= maxEmbedFields-1 {
			return
		}
		out = append(out, discordField{Name: name, Value: r.esc(truncateRunes(value, discordFieldValueMax)), Inline: inline})
	}
	sessionFields := func(valueOf func(m map[string]any) string, nameOf func(m map[string]any) string) {
		list, _ := f["Sessions"].([]any)
		for i, it := range list {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if i >= 6 {
				add("…", fmt.Sprintf("and %d more", len(list)-i), false)
				break
			}
			add(truncateRunes(r.esc(nameOf(m)), discordFieldNameMax), valueOf(m), false)
		}
	}
	trimToSummary := func() {
		if trimDescription {
			if i := strings.Index(e.Description, "\n"); i > 0 {
				e.Description = e.Description[:i]
			}
		}
	}
	detail := func(m map[string]any) string {
		var l []string
		if w := fstr(m, "Why"); w != "" {
			l = append(l, "Why: "+w)
		}
		for _, k := range []string{"Video", "Audio", "Subtitles", "Container", "Hardware", "Speed"} {
			if v := fstr(m, k); v != "" {
				l = append(l, v)
			}
		}
		return strings.Join(l, "\n")
	}

	switch r.ev.Trigger {
	case TrigPlayStarted, TrigPlayStopped, TrigPlayCompleted:
		add("User", fstr(f, "User"), true)
		add("Device", join(fstr(f, "Device"), "("+fstr(f, "Client")+")"), true)
		add("Method", methodName(fstr(f, "Method")), true)
		if r.ev.Trigger != TrigPlayStarted {
			add("Watched", join(fstr(f, "Watched"), "("+fstr(f, "Completion")+")"), true)
			add("Outcome", fstr(f, "Outcome"), true)
		}
		add("Why it is transcoding", fstr(f, "Why"), false)
		add("Stream", detail(map[string]any{"Video": fstr(f, "Video"), "Audio": fstr(f, "Audio"),
			"Subtitles": fstr(f, "Subtitles"), "Container": fstr(f, "Container"), "Hardware": fstr(f, "Hardware"), "Speed": fstr(f, "Speed")}), false)
	case TrigTranscodes:
		trimToSummary()
		sessionFields(func(m map[string]any) string {
			head := join(fstr(m, "Client"), "on "+fstr(m, "Device"))
			if d := detail(m); d != "" {
				return head + "\n" + d
			}
			return head
		}, func(m map[string]any) string { return fstr(m, "User") + " · " + fstr(m, "Title") })
	case TrigBandwidth:
		trimToSummary()
		add("Estimated", fstr(f, "Mbps")+" Mbps", true)
		add("Threshold", fstr(f, "ThresholdMbps")+" Mbps", true)
		add("Streams", fstr(f, "Streams"), true)
		sessionFields(func(m map[string]any) string {
			return fstr(m, "Title") + " · " + fstr(m, "Mbps") + " Mbps · " + methodName(fstr(m, "Method"))
		}, func(m map[string]any) string { return fstr(m, "User") })
	case TrigServerOffline:
		add("Offline for", fstr(f, "OfflineFor"), true)
		add("Last error", fstr(f, "Message"), false)
	case TrigServerRestored:
		add("Was down for", fstr(f, "DownFor"), true)
	case TrigNewUser:
		add("User", fstr(f, "User"), true)
		add("Found by", fstr(f, "Source"), true)
	case TrigNewDevice:
		add("User", fstr(f, "User"), true)
		add("Device", fstr(f, "Device"), true)
		add("App", join(fstr(f, "Client"), fstr(f, "AppVersion")), true)
	case TrigTLSExpiring:
		add("Host", fstr(f, "Host"), true)
		add("Expires", fstr(f, "DaysLeft")+" days", true)
		add("Issuer", fstr(f, "Issuer"), false)
	}
	if p := providerName(r.ev.Provider); p != "" {
		add("Platform", p, true)
	}
	if len(out) == 0 {
		if n := triggerName(r.ev.Trigger); n != "" && r.ev.Trigger != "" {
			add("Alert", n, true)
		}
	}
	return out
}

// videoTranscoded reports whether the session's video is re-encoded, from the
// server's decision when given and otherwise from the codecs and heights.
func videoTranscoded(s providers.Session) bool {
	if s.Transcode != nil && s.Transcode.VideoDecision != "" {
		return isTranscode(s.Transcode.VideoDecision)
	}
	if s.Method != providers.MethodTranscode {
		return false
	}
	if s.Output == nil {
		return false
	}
	src, out := s.Source, *s.Output
	if src.VideoCodec != "" && out.VideoCodec != "" && !strings.EqualFold(src.VideoCodec, out.VideoCodec) {
		return true
	}
	return src.Height > 0 && out.Height > 0 && out.Height != src.Height
}
