package badges

import (
	"regexp"
	"strings"
)

// Facts are what Waywatch knows about a stream or a library item. Empty
// fields are unknown.
type Facts struct {
	Resolution string // as Waywatch shows it: 4K, 1080p, ...
	Video      string // codec
	HDR        string // SDR, HDR10, HDR10+, HLG, DOVI, ...
	Audio      string // codec
	Channels   string
	Release    string // providers.ReleaseTags
}

var words = map[string]string{
	"4k": "2160p", "8k": "4320p",
	"hevc": "HEVC", "h265": "HEVC", "h264": "H264", "avc": "H264", "mpeg2video": "MPEG-2",
	"dovi": "DV", "dolbyvision": "DV",
	"eac3": "EAC3", "ac3": "AC3", "dca": "DTS", "dca-ma": "DTS-HD MA",
	"1": "1.0", "2": "2.0", "6": "5.1", "8": "7.1",
}

// netflix is how release names write it; many packs look for the full name.
var netflix = regexp.MustCompile(`\bNF\b`)

// Text writes facts the way release names do, which is what the patterns of
// packs look for.
func (f Facts) Text() string {
	var out []string
	for _, v := range []string{f.Resolution, f.HDR, f.Video, f.Audio, f.Channels} {
		v = strings.TrimSpace(v)
		if w, ok := words[strings.ToLower(v)]; ok {
			v = w
		}
		if v != "" {
			out = append(out, v)
		}
	}
	if r := strings.TrimSpace(f.Release); r != "" {
		out = append(out, r)
		if netflix.MatchString(r) {
			out = append(out, "Netflix")
		}
	}
	return strings.Join(out, " ")
}
