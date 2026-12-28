package providers

import (
	"regexp"
	"strings"
)

var (
	releaseExt     = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]{1,4}$`)
	releaseIDs     = regexp.MustCompile(`(?i)[\[{(](?:imdb|tmdb|tvdb)(?:id)?[-= ][^\]})]*[\]})]`)
	releaseYear    = regexp.MustCompile(`(?:^|[^0-9A-Za-z])(?:19|20)[0-9]{2}(?:[^0-9A-Za-z]|$)`)
	releaseEpisode = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])s[0-9]{1,3}[ ._-]?e[0-9]{1,4}`)
	releaseQuality = regexp.MustCompile(`(?:^|[^0-9A-Za-z])((?i:[0-9]{3,4}[pi]|4k|uhd|remux|blu-?ray|web[-. ]?(?:dl|rip)|hdtv|dvd(?:rip)?)|AMZN|NF|DSNP|HMAX|ATVP|PMTP|PCOK|HULU|MAX)(?:[^0-9A-Za-z]|$)`)
)

const maxReleaseTags = 160

// ReleaseTags returns the part of a file name that describes the release, such
// as "2160p.NF.WEB-DL.DDP5.1.Atmos.H.265-GROUP", or "" when there is none. The
// folder, title, year and episode title are left out: they would give away the
// file's location, and words in a title are not facts about the file.
func ReleaseTags(path string) string {
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	name = releaseIDs.ReplaceAllString(releaseExt.ReplaceAllString(name, ""), " ")
	if ep := releaseEpisode.FindStringIndex(name); ep != nil {
		name = fromQuality(name[ep[1]:])
	} else if ys := releaseYear.FindAllStringIndex(name, -1); len(ys) > 0 {
		name = name[ys[len(ys)-1][1]:]
	} else {
		name = fromQuality(name)
	}
	name = strings.Trim(strings.ReplaceAll(name, "_", "."), " .-()")
	if len(name) > maxReleaseTags {
		name = strings.ToValidUTF8(name[:maxReleaseTags], "")
	}
	return name
}

func fromQuality(s string) string {
	if m := releaseQuality.FindStringSubmatchIndex(s); m != nil {
		return s[m[2]:]
	}
	return ""
}
