package reports

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/notify"
)

//go:embed report.html.tmpl
var htmlSource string

//go:embed assets/logo.png
var logoPNG []byte

// logoCID is the Content-ID of the logo in report emails.
const logoCID = "logo@waywatch"

// html/template escapes every value for its context, so names and titles
// from media servers cannot inject markup.
var htmlTemplate = template.Must(template.New("report").Parse(htmlSource))

// LogoMode selects how the logo is referenced in HTML.
type LogoMode int

// Logo modes.
const (
	// LogoDataURI embeds the image in the document (downloads and previews).
	LogoDataURI LogoMode = iota
	// LogoCID references the inline image part of an email.
	LogoCID
)

// ---------------------------------------------------------------- view model

type view struct {
	Title, PeriodLabel, Timezone, ServersText, GeneratedAt string
	LogoSrc                                                template.URL
	Footer                                                 []string
	Sections                                               []viewSection
}

type viewSection struct {
	ID       Section
	Title    string
	Note     string
	StatRows [][]viewStat
	Paras    []string
	Tables   []viewTable
}

type viewStat struct{ Label, Value, Sub string }

type viewTable struct {
	Caption string
	Head    []viewCell
	Rows    [][]viewCell
	Empty   string
}

type viewCell struct {
	Text, Sub, Align string
	Img              template.URL // poster shown before the text
	Nowrap           bool
	IsBar            bool
	Bar              int // 1–100
}

func head(cols ...string) []viewCell {
	out := make([]viewCell, len(cols))
	for i, c := range cols {
		align := "left"
		if strings.HasPrefix(c, ">") {
			c, align = c[1:], "right"
		}
		out[i] = viewCell{Text: c, Align: align}
	}
	return out
}

func txt(s string) viewCell { return viewCell{Text: s, Align: "left"} }
func num(s string) viewCell { return viewCell{Text: s, Align: "right", Nowrap: true} }
func bar(pct float64) viewCell {
	if pct < 0 {
		pct = 0
	}
	w := int(pct + 0.5)
	if w < 1 {
		w = 1
	}
	if w > 100 {
		w = 100
	}
	return viewCell{IsBar: true, Bar: w, Align: "left"}
}

func sectionTitle(s Section) string {
	for _, x := range Sections {
		if x.ID == s {
			return x.Name
		}
	}
	return string(s)
}

func sectionNote(s Section) string {
	for _, x := range Sections {
		if x.ID == s {
			return x.Note
		}
	}
	return ""
}

func chunkStats(stats []viewStat, n int) [][]viewStat {
	var out [][]viewStat
	for len(stats) > 0 {
		k := min(n, len(stats))
		out = append(out, stats[:k])
		stats = stats[k:]
	}
	return out
}

func serversText(d *Data) string {
	if d.AllServers {
		if len(d.Servers) == 1 {
			return "Server: " + d.Servers[0].Name
		}
		return fmt.Sprintf("All servers (%d)", len(d.Servers))
	}
	if len(d.Servers) == 0 {
		return "None of the selected servers exist any more."
	}
	names := make([]string, len(d.Servers))
	for i, s := range d.Servers {
		names[i] = s.Name
	}
	label := "Servers: "
	if len(names) == 1 {
		label = "Server: "
	}
	return label + strings.Join(names, ", ")
}

func (d *Data) loc() *time.Location {
	loc, err := LoadZone(d.Period.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func (d *Data) multiServer() bool { return len(d.Servers) > 1 }

func buildView(d *Data, logo LogoMode) *view {
	v := &view{Title: d.Title, PeriodLabel: d.Period.Label, Timezone: d.Period.Timezone, ServersText: serversText(d),
		GeneratedAt: d.GeneratedAt.In(d.loc()).Format("2 Jan 2006 15:04")}
	if d.Branding.ShowLogo {
		if logo == LogoCID {
			v.LogoSrc = template.URL("cid:" + logoCID)
		} else {
			v.LogoSrc = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(logoPNG))
		}
	}
	for _, line := range strings.Split(d.Branding.Footer, "\n") {
		if strings.TrimSpace(line) != "" {
			v.Footer = append(v.Footer, line)
		}
	}
	for _, s := range d.Sections {
		if vs, ok := d.viewSection(s, logo); ok {
			v.Sections = append(v.Sections, vs)
		}
	}
	return v
}

func (d *Data) viewSection(s Section, mode LogoMode) (viewSection, bool) {
	vs := viewSection{ID: s, Title: sectionTitle(s), Note: sectionNote(s)}
	switch s {
	case SecSummary:
		if d.Summary == nil {
			return vs, false
		}
		sm := d.Summary
		var prev analytics.Summary
		if sm.Previous != nil {
			prev = *sm.Previous
		}
		total := sm.Plays
		vs.StatRows = chunkStats([]viewStat{
			{"Plays", fmtInt(sm.Plays), fmtDelta(sm.Plays, prev.Plays, false) + " vs previous"},
			{"Watch time", fmtDuration(sm.WatchedMS), fmtDelta(sm.WatchedMS, prev.WatchedMS, true) + " vs previous"},
			{"Active users", fmtInt(sm.UniqueUsers), "previously " + fmtInt(prev.UniqueUsers)},
			{"Completed", fmtPct(pctOf(sm.Completed, total)), fmtInt(sm.Completed) + " of " + fmtInt(total) + " plays"},
			{"Transcoded", fmtPct(pctOf(sm.Transcode, total)), fmtInt(sm.Transcode) + " plays"},
			{"Peak concurrent streams", fmtInt(int64(sm.PeakConcurrent)), ""},
		}, 3)
		if sm.Plays == 0 {
			vs.Paras = append(vs.Paras, "No finished plays were recorded in this period.")
		}
	case SecTrend:
		if d.Trend == nil {
			return vs, false
		}
		var maxPlays int64
		for _, p := range d.Trend.Points {
			maxPlays = max(maxPlays, p.Plays)
		}
		t := viewTable{Head: head(bucketHeading(d.Trend.Bucket), "Plays", ">Count", ">Watch time")}
		loc := d.loc()
		for _, p := range d.Trend.Points {
			label := time.UnixMilli(p.T).In(loc).Format("Mon 2 Jan")
			if d.Trend.Bucket == "hour" {
				label = time.UnixMilli(p.T).In(loc).Format("15:04")
			}
			t.Rows = append(t.Rows, []viewCell{{Text: label, Align: "left", Nowrap: true}, bar(pctOf(p.Plays, maxPlays)), num(fmtInt(p.Plays)), num(fmtDuration(p.WatchedMS))})
		}
		t.Empty = "No data."
		vs.Tables = []viewTable{t}
	case SecTopMovies, SecTopShows:
		l := d.TopMovies
		if s == SecTopShows {
			l = d.TopShows
		}
		if l == nil {
			return vs, false
		}
		t := viewTable{Head: head("#", "Title", ">Plays", ">Watch time", ">Users"), Empty: "Nothing was watched in this period."}
		for i, it := range l.Items {
			c := txt(it.Title)
			if d.multiServer() {
				c.Sub = it.ServerName
			}
			t.Rows = append(t.Rows, []viewCell{num(strconv.Itoa(i + 1)), c, num(fmtInt(it.Plays)), num(fmtDuration(it.WatchedMS)), num(fmtInt(it.Users))})
		}
		vs.Tables = []viewTable{t}
	case SecTopUsers:
		if d.TopUsers == nil {
			return vs, false
		}
		vs.Tables = []viewTable{rankingTable("", "User", d.TopUsers.Items, "No plays in this period.")}
	case SecTopClients:
		if d.TopClients == nil {
			return vs, false
		}
		vs.Tables = []viewTable{
			rankingTable("Clients", "Client", d.TopClients.Clients, "No plays in this period."),
			rankingTable("Devices", "Device", d.TopClients.Devices, "No plays in this period."),
		}
	case SecQuality:
		q := d.Quality
		if q == nil {
			return vs, false
		}
		total := q.DirectPlay + q.DirectStream + q.Transcode + q.Unknown
		m := viewTable{Caption: "Playback method", Head: head("Method", "Share", ">Plays", ">Share"), Empty: "No plays in this period."}
		if total > 0 {
			for _, r := range []struct {
				k string
				n int64
			}{{"direct_play", q.DirectPlay}, {"direct_stream", q.DirectStream}, {"transcode", q.Transcode}, {"unknown", q.Unknown}} {
				if r.k == "unknown" && r.n == 0 {
					continue
				}
				m.Rows = append(m.Rows, []viewCell{txt(methodLabel(r.k)), bar(pctOf(r.n, total)), num(fmtInt(r.n)), num(fmtPct(pctOf(r.n, total)))})
			}
		}
		reasons := viewTable{Caption: "Transcode reasons", Head: head("Reason", ">Plays"), Empty: "No transcodes in this period."}
		for _, it := range q.TranscodeReasons {
			reasons.Rows = append(reasons.Rows, []viewCell{txt(humanize(it.Label)), num(fmtInt(it.Plays))})
		}
		res := viewTable{Caption: "Delivered resolution", Head: head("Resolution", ">Plays", ">Watch time"), Empty: "No plays in this period."}
		for _, it := range q.StreamResolution {
			res.Rows = append(res.Rows, []viewCell{txt(it.Label), num(fmtInt(it.Plays)), num(fmtDuration(it.WatchedMS))})
		}
		vs.Tables = []viewTable{m, reasons, res}
		vs.Note = "A transcode may list several reasons, so reason counts can add up to more than the transcoded plays."
	case SecBandwidth:
		b := d.Bandwidth
		if b == nil {
			return vs, false
		}
		vs.StatRows = chunkStats([]viewStat{
			{"Estimated data delivered", fmtBytes(b.EstBytes), ""},
			{"Average bitrate", fmtMbps(b.AvgMbps), "estimated, over watch time"},
			{"Watch time", fmtDuration(b.WatchedMS), ""},
		}, 3)
		if len(b.PerServer) > 1 || (len(b.PerServer) == 1 && d.multiServer()) {
			t := viewTable{Caption: "Per server", Head: head("Server", ">Plays", ">Estimated data"), Empty: "No plays in this period."}
			for _, sv := range b.PerServer {
				t.Rows = append(t.Rows, []viewCell{txt(sv.ServerName), num(fmtInt(sv.Plays)), num(fmtBytes(sv.EstBytes))})
			}
			vs.Tables = []viewTable{t}
		}
	case SecAvailability:
		a := d.Availability
		if a == nil {
			return vs, false
		}
		t := viewTable{Head: head("Server", ">Uptime", ">Checks", ">Failed", ">Avg. latency"), Empty: "No servers."}
		for _, sv := range a.Servers {
			t.Rows = append(t.Rows, []viewCell{txt(sv.ServerName), num(fmtUptime(sv.UptimePct)), num(fmtInt(sv.Checks)), num(fmtInt(sv.Failed)), num(fmtLatency(sv.AvgLatencyMS))})
		}
		vs.Tables = []viewTable{t}
	case SecRecentlyAdded:
		r := d.Recent
		if r == nil {
			return vs, false
		}
		if len(r.Servers) == 0 {
			vs.Paras = []string{"No servers."}
		}
		loc := d.loc()
		for _, sv := range r.Servers {
			if !sv.Available {
				vs.Paras = append(vs.Paras, sv.ServerName+": "+sv.Reason)
				continue
			}
			if sv.Total == 0 {
				vs.Paras = append(vs.Paras, sv.ServerName+": nothing was added in this period.")
				continue
			}
			prefix := ""
			if d.multiServer() {
				prefix = sv.ServerName + " – "
			}
			if len(sv.Movies) > 0 {
				t := viewTable{Caption: prefix + "Movies", Head: head("Title", ">Added")}
				for _, it := range sv.Movies {
					title := txt(movieTitle(it.Title, it.Year))
					title.Img = d.posterSrc(sv.ServerID, it.ImageID, mode)
					t.Rows = append(t.Rows, []viewCell{title, num(it.AddedAt.In(loc).Format("2 Jan"))})
				}
				vs.Tables = append(vs.Tables, t)
			}
			if len(sv.Shows) > 0 {
				t := viewTable{Caption: prefix + "Episodes", Head: head("Series", ">Episodes", "Episodes added")}
				for _, sh := range sv.Shows {
					labels := strings.Join(sh.Labels, ", ")
					if sh.Episodes > len(sh.Labels) {
						labels += ", …"
					}
					title := txt(sh.SeriesTitle)
					title.Img = d.posterSrc(sv.ServerID, sh.ImageID, mode)
					t.Rows = append(t.Rows, []viewCell{title, num(fmtInt(int64(sh.Episodes))), txt(labels)})
				}
				vs.Tables = append(vs.Tables, t)
			}
			if len(sv.Other) > 0 {
				t := viewTable{Caption: prefix + "Other", Head: head("Title", "Type", ">Added")}
				for _, it := range sv.Other {
					t.Rows = append(t.Rows, []viewCell{txt(it.Title), txt(humanize(it.Type)), num(it.AddedAt.In(loc).Format("2 Jan"))})
				}
				vs.Tables = append(vs.Tables, t)
			}
			if sv.Partial && sv.Tracked {
				vs.Paras = append(vs.Paras, sv.ServerName+": only the newest "+strconv.Itoa(trackedLimit)+" additions are counted; more were added in this period.")
			} else if sv.Partial {
				vs.Paras = append(vs.Paras, sv.ServerName+": only the newest "+strconv.Itoa(recentFetchLimit)+" items were checked; more may have been added in this period.")
			} else if len(sv.Movies) < sv.MovieCount || len(sv.Other) < sv.OtherCount || len(sv.Shows) < sv.SeriesCount {
				vs.Paras = append(vs.Paras, fmt.Sprintf("%s: %d items were added; the newest %d movies, series and other items are listed.", sv.ServerName, sv.Total, maxRecentListed))
			}
		}
	default:
		return vs, false
	}
	return vs, true
}

func bucketHeading(b string) string {
	if b == "hour" {
		return "Hour"
	}
	return "Day"
}

func rankingTable(caption, col string, items []analytics.Item, empty string) viewTable {
	t := viewTable{Caption: caption, Head: head("#", col, ">Plays", ">Watch time"), Empty: empty}
	for i, it := range items {
		t.Rows = append(t.Rows, []viewCell{num(strconv.Itoa(i + 1)), txt(it.Label), num(fmtInt(it.Plays)), num(fmtDuration(it.WatchedMS))})
	}
	return t
}

// ---------------------------------------------------------------- renderers

// RenderHTML renders the self-contained HTML document: inline styles, no
// scripts and no remote resources. The logo is a data URI (LogoDataURI) or
// a cid: reference to an email's inline part (LogoCID).
func RenderHTML(d *Data, logo LogoMode) (string, error) {
	var b bytes.Buffer
	if err := htmlTemplate.Execute(&b, buildView(d, logo)); err != nil {
		return "", err
	}
	return b.String(), nil
}

// RenderJSON writes the report document as indented JSON.
func RenderJSON(w io.Writer, d *Data) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(d)
}

// RenderCSV writes the report as one long-format table with the columns
// section, rank, label, metric and value. Durations are seconds and data
// sizes bytes, so spreadsheets can compute with them.
func RenderCSV(w io.Writer, d *Data) error {
	cw := csv.NewWriter(w)
	row := func(section, rank, label, metric, value string) {
		_ = cw.Write([]string{section, rank, csvSafe(label), metric, csvSafe(value)})
	}
	i64 := func(v int64) string { return strconv.FormatInt(v, 10) }
	sec := func(ms int64) string { return strconv.FormatInt(ms/1000, 10) }
	f64 := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', 2, 64)
	}
	row("section", "rank", "label", "metric", "value")
	row("report", "", d.Title, "period_from", d.Period.From.Format(time.RFC3339))
	row("report", "", d.Title, "period_to", d.Period.To.Format(time.RFC3339))
	row("report", "", d.Title, "timezone", d.Period.Timezone)
	for _, s := range d.Servers {
		row("report", "", s.Name, "server_id", i64(s.ID))
	}
	ranked := func(section string, items []analytics.Item) {
		for i, it := range items {
			r := strconv.Itoa(i + 1)
			row(section, r, it.Label, "plays", i64(it.Plays))
			row(section, r, it.Label, "watched_seconds", sec(it.WatchedMS))
		}
	}
	for _, s := range d.Sections {
		switch s {
		case SecSummary:
			if sm := d.Summary; sm != nil {
				for _, m := range []struct {
					k string
					v int64
				}{{"plays", sm.Plays}, {"watched_seconds", sm.WatchedMS / 1000}, {"paused_seconds", sm.PausedMS / 1000}, {"active_users", sm.UniqueUsers},
					{"completed", sm.Completed}, {"abandoned", sm.Abandoned}, {"direct_play", sm.DirectPlay}, {"direct_stream", sm.DirectStream},
					{"transcode", sm.Transcode}, {"unknown_method", sm.UnknownMethod}, {"estimated_bytes", sm.EstBytes}, {"peak_concurrent", int64(sm.PeakConcurrent)}} {
					row("summary", "", "", m.k, i64(m.v))
				}
				if p := sm.Previous; p != nil {
					row("summary", "", "previous period", "plays", i64(p.Plays))
					row("summary", "", "previous period", "watched_seconds", sec(p.WatchedMS))
					row("summary", "", "previous period", "active_users", i64(p.UniqueUsers))
				}
			}
		case SecTrend:
			if t := d.Trend; t != nil {
				for _, p := range t.Points {
					label := time.UnixMilli(p.T).In(d.loc()).Format(time.RFC3339)
					row("trend", "", label, "plays", i64(p.Plays))
					row("trend", "", label, "watched_seconds", sec(p.WatchedMS))
				}
			}
		case SecTopMovies, SecTopShows:
			l, name := d.TopMovies, "top_movies"
			if s == SecTopShows {
				l, name = d.TopShows, "top_shows"
			}
			if l != nil {
				for i, it := range l.Items {
					r := strconv.Itoa(i + 1)
					row(name, r, it.Title, "server", it.ServerName)
					row(name, r, it.Title, "plays", i64(it.Plays))
					row(name, r, it.Title, "watched_seconds", sec(it.WatchedMS))
					row(name, r, it.Title, "users", i64(it.Users))
				}
			}
		case SecTopUsers:
			if d.TopUsers != nil {
				ranked("top_users", d.TopUsers.Items)
			}
		case SecTopClients:
			if c := d.TopClients; c != nil {
				ranked("top_clients", c.Clients)
				ranked("top_devices", c.Devices)
			}
		case SecQuality:
			if q := d.Quality; q != nil {
				row("playback_quality", "", "Direct play", "plays", i64(q.DirectPlay))
				row("playback_quality", "", "Direct stream", "plays", i64(q.DirectStream))
				row("playback_quality", "", "Transcode", "plays", i64(q.Transcode))
				row("playback_quality", "", "Unknown", "plays", i64(q.Unknown))
				ranked("transcode_reasons", q.TranscodeReasons)
				ranked("stream_resolution", q.StreamResolution)
			}
		case SecBandwidth:
			if b := d.Bandwidth; b != nil {
				row("bandwidth", "", "all", "estimated_bytes", i64(b.EstBytes))
				row("bandwidth", "", "all", "average_mbps_estimated", f64(b.AvgMbps))
				for _, sv := range b.PerServer {
					row("bandwidth", "", sv.ServerName, "plays", i64(sv.Plays))
					row("bandwidth", "", sv.ServerName, "estimated_bytes", i64(sv.EstBytes))
				}
			}
		case SecAvailability:
			if a := d.Availability; a != nil {
				for _, sv := range a.Servers {
					row("availability", "", sv.ServerName, "checks", i64(sv.Checks))
					row("availability", "", sv.ServerName, "failed", i64(sv.Failed))
					row("availability", "", sv.ServerName, "uptime_pct", f64(sv.UptimePct))
					row("availability", "", sv.ServerName, "avg_latency_ms", f64(sv.AvgLatencyMS))
				}
			}
		case SecRecentlyAdded:
			if r := d.Recent; r != nil {
				for _, sv := range r.Servers {
					if !sv.Available {
						row("recently_added", "", sv.ServerName, "unavailable", sv.Reason)
						continue
					}
					row("recently_added", "", sv.ServerName, "items_added", strconv.Itoa(sv.Total))
					for _, it := range sv.Movies {
						row("recently_added", "", it.Title, "movie_added_at", it.AddedAt.Format(time.RFC3339))
					}
					for _, sh := range sv.Shows {
						row("recently_added", "", sh.SeriesTitle, "episodes_added", strconv.Itoa(sh.Episodes))
					}
					for _, it := range sv.Other {
						row("recently_added", "", it.Title, it.Type+"_added_at", it.AddedAt.Format(time.RFC3339))
					}
				}
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// ---------------------------------------------------------------- chat summary

// Summary renders the concise plain-text summary used by chat channels,
// plus highlights as fields (shown as Discord embed fields).
func RenderSummary(d *Data) (lead, text string, fields []notify.MessageField) {
	lead = d.Period.Label + " (" + d.Period.Timezone + ")\n" + serversText(d)
	var lines []string
	add := func(name, value string, inline bool) {
		if value == "" {
			return
		}
		lines = append(lines, name+": "+value)
		fields = append(fields, notify.MessageField{Name: name, Value: value, Inline: inline})
	}
	for _, s := range d.Sections {
		switch s {
		case SecSummary:
			if sm := d.Summary; sm != nil {
				prev := int64(0)
				if sm.Previous != nil {
					prev = sm.Previous.Plays
				}
				add("Plays", fmtInt(sm.Plays)+" ("+fmtDelta(sm.Plays, prev, false)+")", true)
				add("Watch time", fmtDuration(sm.WatchedMS), true)
				add("Active users", fmtInt(sm.UniqueUsers), true)
				add("Peak concurrent streams", fmtInt(int64(sm.PeakConcurrent)), true)
			}
		case SecTopMovies:
			if l := d.TopMovies; l != nil && len(l.Items) > 0 {
				add("Top movie", l.Items[0].Title+" ("+fmtInt(l.Items[0].Plays)+" plays)", false)
			}
		case SecTopShows:
			if l := d.TopShows; l != nil && len(l.Items) > 0 {
				add("Top show", l.Items[0].Title+" ("+fmtInt(l.Items[0].Plays)+" plays)", false)
			}
		case SecTopUsers:
			if l := d.TopUsers; l != nil && len(l.Items) > 0 {
				add("Top user", l.Items[0].Label+" ("+fmtInt(l.Items[0].Plays)+" plays)", false)
			}
		case SecTopClients:
			if c := d.TopClients; c != nil && len(c.Clients) > 0 {
				add("Top client", c.Clients[0].Label+" ("+fmtInt(c.Clients[0].Plays)+" plays)", false)
			}
		case SecQuality:
			if q := d.Quality; q != nil {
				total := q.DirectPlay + q.DirectStream + q.Transcode + q.Unknown
				if total > 0 {
					add("Playback", fmt.Sprintf("direct play %s · direct stream %s · transcode %s",
						fmtPct(pctOf(q.DirectPlay, total)), fmtPct(pctOf(q.DirectStream, total)), fmtPct(pctOf(q.Transcode, total))), false)
				}
			}
		case SecBandwidth:
			if b := d.Bandwidth; b != nil {
				add("Estimated data", fmtBytes(b.EstBytes), true)
			}
		case SecAvailability:
			if a := d.Availability; a != nil && len(a.Servers) > 0 {
				parts := make([]string, 0, len(a.Servers))
				for i, sv := range a.Servers {
					if i == 8 {
						parts = append(parts, fmt.Sprintf("and %d more", len(a.Servers)-8))
						break
					}
					parts = append(parts, sv.ServerName+" "+fmtUptime(sv.UptimePct))
				}
				add("Availability", strings.Join(parts, " · "), false)
			}
		case SecRecentlyAdded:
			if r := d.Recent; r != nil {
				var movies, episodes, other, unavailable int
				for _, sv := range r.Servers {
					if !sv.Available {
						unavailable++
						continue
					}
					movies += sv.MovieCount
					episodes += sv.EpisodeCount
					other += sv.OtherCount
				}
				v := fmt.Sprintf("%d movies, %d episodes", movies, episodes)
				if other > 0 {
					v += fmt.Sprintf(", %d other", other)
				}
				if unavailable > 0 {
					v += fmt.Sprintf(" (%d servers unavailable)", unavailable)
				}
				add("Recently added", v, false)
			}
		}
	}
	text = d.Title + "\n" + lead
	if len(lines) > 0 {
		text += "\n\n" + strings.Join(lines, "\n")
	}
	if d.Branding.Footer != "" {
		text += "\n\n" + d.Branding.Footer
	}
	return lead, text, fields
}

// movieTitle appends " (year)" unless the title already ends with it:
// without online metadata, Jellyfin titles a movie after its folder, for
// example "Late Arrival (2025)", and still reports the year.
func movieTitle(title string, year *int) string {
	if year == nil {
		return title
	}
	suffix := fmt.Sprintf("(%d)", *year)
	if strings.HasSuffix(strings.TrimSpace(title), suffix) {
		return title
	}
	return title + " " + suffix
}
