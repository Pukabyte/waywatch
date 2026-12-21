package notify

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Event is one occurrence a rule can react to.
type Event struct {
	Trigger    Trigger
	ServerID   int64
	ServerName string
	Provider   string
	At         time.Time
	// Key is the cooldown subject (for example server + user). Cooldowns
	// are tracked per rule + Key.
	Key string
	// Occurrence identifies this exact occurrence; the same rule never
	// handles the same occurrence twice (deduplication).
	Occurrence string
	// Fields are the trigger-specific template fields.
	Fields     map[string]any
	Escalation bool
	Test       bool
	Sample     bool

	// Filter attributes.
	user, itemType, method, client, outcome string
	// Video facts for the downscale filter; 0 = not reported.
	srcHeight, outHeight int
	videoTranscoded      bool
	watchedMS            int64
	metric               float64 // transcodes, Mbps or days left
	agentID, checkID     int64   // infrastructure triggers
	probeStatus          string  // probe_failure: partial or down
	// sev overrides the trigger's severity (probe_failure: down is critical).
	sev string
}

// data returns the template data: common fields plus trigger fields.
func (e *Event) data() map[string]any {
	d := make(map[string]any, len(e.Fields)+10)
	for k, v := range e.Fields {
		d[k] = v
	}
	d["Trigger"] = string(e.Trigger)
	d["TriggerName"] = triggerName(e.Trigger)
	d["Severity"] = e.severity()
	d["ServerID"] = e.ServerID
	d["ServerName"] = e.ServerName
	d["Provider"] = e.Provider
	d["At"] = e.At.UTC()
	d["Test"] = e.Test
	d["Sample"] = e.Sample
	d["Escalation"] = e.Escalation
	return d
}

func (e *Event) severity() string {
	if e.Escalation {
		return SevCritical
	}
	if e.sev != "" {
		return e.sev
	}
	return triggerSeverity(e.Trigger)
}

func fullTitle(series, title string) string {
	if series != "" && title != "" {
		return series + " - " + title
	}
	if title == "" {
		return series
	}
	return title
}

// humanDuration renders d as "1h 05m", "12m" or "40s".
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// playEvent converts a play.* payload.
func playEvent(t Trigger, p sessions.PlaySummary, at time.Time) *Event {
	f := map[string]any{
		"User": p.UserName, "Title": p.Title, "SeriesTitle": p.SeriesTitle, "FullTitle": fullTitle(p.SeriesTitle, p.Title),
		"ItemType": p.ItemType, "Client": p.Client, "Device": p.DeviceName, "Method": p.Method, "PlayID": p.PlayID,
	}
	explainStream(providers.Session{Method: providers.PlayMethod(p.Method), Source: p.Source, Output: p.Output,
		Transcode: p.Transcode, SubtitleBurnIn: p.SubtitleBurnIn}).fields(f)
	if t != TrigPlayStarted {
		f["Outcome"] = p.Outcome
		f["Watched"] = humanDuration(time.Duration(p.WatchedMS) * time.Millisecond)
		f["WatchedMinutes"] = p.WatchedMS / 60000
		f["Completion"] = ""
		if p.Completion != nil {
			f["Completion"] = fmt.Sprintf("%.0f%%", *p.Completion)
		}
	}
	var outH int
	if p.Output != nil {
		outH = p.Output.Height
	}
	vtc := videoTranscoded(providers.Session{Method: providers.PlayMethod(p.Method), Source: p.Source, Output: p.Output, Transcode: p.Transcode})
	return &Event{Trigger: t, ServerID: p.ServerID, ServerName: p.ServerName, At: at,
		srcHeight: p.Source.Height, outHeight: outH, videoTranscoded: vtc,
		Key:        fmt.Sprintf("server:%d:user:%s", p.ServerID, strings.ToLower(p.UserName)),
		Occurrence: fmt.Sprintf("%s:server:%d:play:%d", t, p.ServerID, p.PlayID),
		Fields:     f, user: p.UserName, itemType: p.ItemType, method: p.Method, client: p.Client, outcome: p.Outcome, watchedMS: p.WatchedMS}
}

// liveMetrics summarizes a snapshot for the transcoding and bandwidth triggers.
type liveMetrics struct {
	transcodes     int
	playing        int
	mbps           float64
	transcodeList  []any
	bandwidthList  []any
	serverName     string
	providerString string
}

func sessionBitrate(s providers.Session) int64 {
	if s.Output != nil && s.Output.Bitrate > 0 {
		return s.Output.Bitrate
	}
	return s.Source.Bitrate
}

// transcodesFor counts the transcoding sessions of snap that pass c's video
// downscale filter, with their template items. With no filter set it is the
// plain transcode list.
func transcodesFor(snap *sessions.ServerSnapshot, c Conditions) (int, []any) {
	list := []any{}
	for _, ls := range snap.Sessions {
		if ls.Method != providers.MethodTranscode {
			continue
		}
		var outH int
		if ls.Output != nil {
			outH = ls.Output.Height
		}
		if !c.downscales(ls.Source.Height, outH, videoTranscoded(ls.Session)) {
			continue
		}
		item := map[string]any{"User": ls.UserName, "Title": fullTitle(ls.Item.SeriesTitle, ls.Item.Title), "Client": ls.Client,
			"Device": ls.DeviceName, "Method": string(ls.Method), "State": string(ls.State), "Mbps": round1(float64(sessionBitrate(ls.Session)) / 1e6)}
		explainStream(ls.Session).fields(item)
		list = append(list, item)
	}
	return len(list), list
}

func metricsOf(snap *sessions.ServerSnapshot) liveMetrics {
	m := liveMetrics{transcodeList: []any{}, bandwidthList: []any{}, serverName: snap.ServerName, providerString: snap.Provider}
	var bps int64
	for _, ls := range snap.Sessions {
		item := map[string]any{"User": ls.UserName, "Title": fullTitle(ls.Item.SeriesTitle, ls.Item.Title), "Client": ls.Client,
			"Device": ls.DeviceName, "Method": string(ls.Method), "State": string(ls.State), "Mbps": round1(float64(sessionBitrate(ls.Session)) / 1e6)}
		explainStream(ls.Session).fields(item)
		if ls.Method == providers.MethodTranscode {
			m.transcodes++
			m.transcodeList = append(m.transcodeList, item)
		}
		if ls.State == providers.StatePlaying {
			m.playing++
			bps += sessionBitrate(ls.Session)
			m.bandwidthList = append(m.bandwidthList, item)
		}
	}
	m.mbps = round1(float64(bps) / 1e6)
	return m
}

// Conditions are a rule's filters and thresholds. Which keys apply depends
// on the trigger (TriggerInfo.Conditions).
type Conditions struct {
	Users             []string `json:"users,omitempty"`         // only these user names (case-insensitive)
	ExcludeUsers      []string `json:"exclude_users,omitempty"` // never these user names
	ItemTypes         []string `json:"item_types,omitempty"`
	Methods           []string `json:"methods,omitempty"`
	Clients           []string `json:"clients,omitempty"` // client application names (case-insensitive)
	Outcomes          []string `json:"outcomes,omitempty"`
	MinWatchedMinutes int      `json:"min_watched_minutes,omitempty"`
	MinTranscodes     int      `json:"min_transcodes,omitempty"`
	// Video downscale filter (play_started and excessive_transcoding): only
	// streams whose video is transcoded, from a source at least this tall to an
	// output at most that tall, in pixels. 2000 and 1080 mean 4K down to 1080p.
	MinSourceHeight int     `json:"min_source_height,omitempty"`
	MaxOutputHeight int     `json:"max_output_height,omitempty"`
	MinMbps         float64 `json:"min_mbps,omitempty"`
	DaysBefore      int     `json:"days_before,omitempty"`

	// Infrastructure triggers (see infra.go).
	ThresholdPercent float64  `json:"threshold_percent,omitempty"` // CPU, memory, GPU, disk used
	MinFreeGiB       float64  `json:"min_free_gib,omitempty"`      // disk: free space below this
	HoldMinutes      int      `json:"hold_minutes,omitempty"`      // how long the condition must last
	Agents           []int64  `json:"agents,omitempty"`            // only these agent ids
	Mounts           []string `json:"mounts,omitempty"`            // disk: only these mount points or drives
	GPUMetrics       []string `json:"gpu_metrics,omitempty"`       // utilization, encoder, decoder, engine
	Checks           []int64  `json:"checks,omitempty"`            // only these probe check ids
	ProbeStatuses    []string `json:"probe_statuses,omitempty"`    // partial, down

	// Temperature, swap, network and container triggers (infra_alerts.go).
	ThresholdCelsius   float64  `json:"threshold_celsius,omitempty"`     // temperature at or above
	TempSources        []string `json:"temp_sources,omitempty"`          // sensor, gpu
	Sensors            []string `json:"sensors,omitempty"`               // only these sensor or GPU labels
	Interfaces         []string `json:"interfaces,omitempty"`            // only these network interfaces
	Directions         []string `json:"directions,omitempty"`            // rx, tx
	MinErrorsPerMinute float64  `json:"min_errors_per_minute,omitempty"` // network errors
	Containers         []string `json:"containers,omitempty"`            // only these container ids
	ThresholdMiB       float64  `json:"threshold_mib,omitempty"`         // container memory at or above
	Hysteresis         float64  `json:"hysteresis,omitempty"`            // re-arm only below threshold minus this
	// CDN degradation triggers (see cdn.go).
	CDNMetric        string  `json:"cdn_metric,omitempty"`         // throughput (default) or ttfb
	CDNLimit         float64 `json:"cdn_limit,omitempty"`          // Mbit/s floor or ms ceiling
	CDNSlowerPercent float64 `json:"cdn_slower_percent,omitempty"` // worse than the origin by more than this
	ConsecutiveRuns  int     `json:"consecutive_runs,omitempty"`   // degraded comparisons in a row
}

func (c *Conditions) setKeys() []string {
	var k []string
	add := func(set bool, name string) {
		if set {
			k = append(k, name)
		}
	}
	add(len(c.Users) > 0, "users")
	add(len(c.ExcludeUsers) > 0, "exclude_users")
	add(len(c.ItemTypes) > 0, "item_types")
	add(len(c.Methods) > 0, "methods")
	add(len(c.Clients) > 0, "clients")
	add(len(c.Outcomes) > 0, "outcomes")
	add(c.MinWatchedMinutes != 0, "min_watched_minutes")
	add(c.MinTranscodes != 0, "min_transcodes")
	add(c.MinSourceHeight != 0, "min_source_height")
	add(c.MaxOutputHeight != 0, "max_output_height")
	add(c.MinMbps != 0, "min_mbps")
	add(c.DaysBefore != 0, "days_before")
	add(c.ThresholdPercent != 0, "threshold_percent")
	add(c.MinFreeGiB != 0, "min_free_gib")
	add(c.HoldMinutes != 0, "hold_minutes")
	add(len(c.Agents) > 0, "agents")
	add(len(c.Mounts) > 0, "mounts")
	add(len(c.GPUMetrics) > 0, "gpu_metrics")
	add(len(c.Checks) > 0, "checks")
	add(len(c.ProbeStatuses) > 0, "probe_statuses")
	add(c.ThresholdCelsius != 0, "threshold_celsius")
	add(len(c.TempSources) > 0, "temp_sources")
	add(len(c.Sensors) > 0, "sensors")
	add(len(c.Interfaces) > 0, "interfaces")
	add(len(c.Directions) > 0, "directions")
	add(c.MinErrorsPerMinute != 0, "min_errors_per_minute")
	add(len(c.Containers) > 0, "containers")
	add(c.ThresholdMiB != 0, "threshold_mib")
	add(c.Hysteresis != 0, "hysteresis")
	add(c.CDNMetric != "", "cdn_metric")
	add(c.CDNLimit != 0, "cdn_limit")
	add(c.CDNSlowerPercent != 0, "cdn_slower_percent")
	add(c.ConsecutiveRuns != 0, "consecutive_runs")
	return k
}

var (
	validItemTypes = []string{"movie", "episode", "track", "audiobook", "video", "livetv", "other"}
	validMethods   = []string{"direct_play", "direct_stream", "transcode", "unknown"}
	validOutcomes  = []string{"completed", "abandoned", "interrupted", "estimated", "unknown"}
)

func cleanList(name string, in []string, allowed []string) ([]string, error) {
	if len(in) > 100 {
		return nil, fmt.Errorf("%s: at most 100 entries", name)
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len(v) > 200 {
			return nil, fmt.Errorf("%s: entry too long", name)
		}
		if allowed != nil && !slices.Contains(allowed, v) {
			return nil, fmt.Errorf("%s: %q is not one of %s", name, v, strings.Join(allowed, ", "))
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// normalize validates c for trigger t and fills default thresholds.
func (c *Conditions) normalize(t Trigger) error {
	ti, ok := lookupTrigger(t)
	if !ok {
		return errors.New("unknown trigger")
	}
	var err error
	if c.Users, err = cleanList("users", c.Users, nil); err != nil {
		return err
	}
	if c.ExcludeUsers, err = cleanList("exclude_users", c.ExcludeUsers, nil); err != nil {
		return err
	}
	if c.Clients, err = cleanList("clients", c.Clients, nil); err != nil {
		return err
	}
	if c.ItemTypes, err = cleanList("item_types", c.ItemTypes, validItemTypes); err != nil {
		return err
	}
	if c.Methods, err = cleanList("methods", c.Methods, validMethods); err != nil {
		return err
	}
	if c.Outcomes, err = cleanList("outcomes", c.Outcomes, validOutcomes); err != nil {
		return err
	}
	if err := c.normalizeInfra(t); err != nil {
		return err
	}
	if err := c.normalizeCDN(t); err != nil {
		return err
	}
	for _, k := range c.setKeys() {
		if !slices.Contains(ti.Conditions, k) {
			return fmt.Errorf("condition %s does not apply to trigger %s", k, t)
		}
	}
	switch t {
	case TrigTranscodes:
		if c.MinTranscodes == 0 {
			c.MinTranscodes = 3
		}
		if c.MinTranscodes < 1 || c.MinTranscodes > 1000 {
			return errors.New("min_transcodes must be between 1 and 1000")
		}
	case TrigBandwidth:
		if c.MinMbps <= 0 || c.MinMbps > 1_000_000 || math.IsNaN(c.MinMbps) {
			return errors.New("min_mbps is required and must be a positive number of Mbit/s")
		}
	case TrigTLSExpiring:
		if c.DaysBefore == 0 {
			c.DaysBefore = 14
		}
		if c.DaysBefore < 1 || c.DaysBefore > 365 {
			return errors.New("days_before must be between 1 and 365")
		}
	}
	if c.MinSourceHeight < 0 || c.MinSourceHeight > 20000 || c.MaxOutputHeight < 0 || c.MaxOutputHeight > 20000 {
		return errors.New("min_source_height and max_output_height must be between 0 and 20000 pixels")
	}
	if c.MinWatchedMinutes < 0 || c.MinWatchedMinutes > 100000 {
		return errors.New("min_watched_minutes must be between 0 and 100000")
	}
	return nil
}

// downscales reports whether a stream passes the video downscale filter: its
// video is transcoded, the source is at least MinSourceHeight tall and what is
// delivered is at most MaxOutputHeight tall. A height the server did not
// report (0) never passes a limit that depends on it.
func (c *Conditions) downscales(srcH, outH int, videoTranscoded bool) bool {
	if c.MinSourceHeight == 0 && c.MaxOutputHeight == 0 {
		return true
	}
	if !videoTranscoded {
		return false
	}
	if c.MinSourceHeight > 0 && srcH < c.MinSourceHeight {
		return false
	}
	if c.MaxOutputHeight > 0 && (outH == 0 || outH > c.MaxOutputHeight) {
		return false
	}
	return true
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// match applies the filters (not thresholds, which are evaluated by the
// engine for snapshot-based triggers) to e.
func (c *Conditions) match(e *Event) bool {
	if len(c.Users) > 0 && !containsFold(c.Users, e.user) {
		return false
	}
	if len(c.ExcludeUsers) > 0 && containsFold(c.ExcludeUsers, e.user) {
		return false
	}
	if len(c.Clients) > 0 && !containsFold(c.Clients, e.client) {
		return false
	}
	if len(c.ItemTypes) > 0 && !slices.Contains(c.ItemTypes, e.itemType) {
		return false
	}
	if len(c.Methods) > 0 && !slices.Contains(c.Methods, e.method) {
		return false
	}
	if len(c.Outcomes) > 0 && !slices.Contains(c.Outcomes, e.outcome) {
		return false
	}
	if (c.MinSourceHeight > 0 || c.MaxOutputHeight > 0) && (e.Trigger == TrigPlayStarted || e.Trigger == TrigPlayStopped || e.Trigger == TrigPlayCompleted) &&
		!c.downscales(e.srcHeight, e.outHeight, e.videoTranscoded) {
		return false
	}
	if c.MinWatchedMinutes > 0 && e.watchedMS < int64(c.MinWatchedMinutes)*60000 {
		return false
	}
	if e.Trigger == TrigTLSExpiring && e.metric > float64(c.DaysBefore) {
		return false
	}
	if len(c.Agents) > 0 && !slices.Contains(c.Agents, e.agentID) {
		return false
	}
	if len(c.Checks) > 0 && !slices.Contains(c.Checks, e.checkID) {
		return false
	}
	if e.Trigger == TrigProbeFailure && len(c.ProbeStatuses) > 0 && !slices.Contains(c.ProbeStatuses, e.probeStatus) {
		return false
	}
	return true
}
