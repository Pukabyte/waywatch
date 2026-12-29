// Package metrics renders Waywatch's Prometheus endpoint (/metrics) in the
// text exposition format, written by hand with internal/promtext.
//
// Cardinality is bounded by design: labels identify servers (id, name,
// provider), integrations (id, name, kind) and small fixed enumerations
// (play state, play method, library kind, delivery status, channel kind).
// No metric is labelled by user, item, IP address, device or session.
// Every metric is documented in docs/prometheus.md.
package metrics

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/promtext"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Settings controls the endpoint. Both default to false: the endpoint does
// not exist until an administrator enables it, and then requires a bearer
// token with the metrics.view permission unless unauthenticated scraping is
// explicitly allowed.
type Settings struct {
	Enabled              bool `json:"enabled"`
	AllowUnauthenticated bool `json:"allow_unauthenticated"`
}

const settingsKey = "metrics"

// dbTTL is how long values read from the database are reused between
// scrapes, so frequent scrapes do not repeat the larger queries.
const dbTTL = 30 * time.Second

// Collector gathers the metrics.
type Collector struct {
	db           *database.DB
	servers      *servers.Store
	tracker      *sessions.Tracker
	integrations *integrations.Store
	log          *slog.Logger
	version      string
	started      time.Time
	dbPath       string
	providers    *ProviderRecorder

	settings atomic.Pointer[Settings]

	mu       sync.Mutex
	cached   *dbSnapshot
	cachedAt time.Time
	now      func() time.Time
}

// Options configures a Collector.
type Options struct {
	DB           *database.DB
	Servers      *servers.Store
	Tracker      *sessions.Tracker
	Integrations *integrations.Store
	Log          *slog.Logger
	Version      string
	StartedAt    time.Time
	DBPath       string // for waywatch_database_size_bytes; empty = omitted
}

// New creates a collector.
func New(o Options) *Collector {
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	recorder := newProviderRecorder()
	if o.Servers != nil {
		o.Servers.SetProviderObserver(recorder)
	}
	return &Collector{db: o.DB, servers: o.Servers, tracker: o.Tracker, integrations: o.Integrations, log: o.Log, providers: recorder,
		version: o.Version, started: o.StartedAt, dbPath: o.DBPath, now: time.Now}
}

// Settings returns the endpoint settings (cached after the first read).
func (c *Collector) Settings(ctx context.Context) (Settings, error) {
	if s := c.settings.Load(); s != nil {
		return *s, nil
	}
	var raw string
	err := c.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingsKey).Scan(&raw)
	s := Settings{}
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return Settings{}, err
	default:
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return Settings{}, err
		}
	}
	c.settings.Store(&s)
	return s, nil
}

// SaveSettings stores new settings.
func (c *Collector) SaveSettings(ctx context.Context, s Settings) error {
	b, _ := json.Marshal(s)
	_, err := c.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, settingsKey, string(b), database.NowMS())
	if err != nil {
		return err
	}
	c.settings.Store(&s)
	return nil
}

// serverLabels identifies a media server in every server metric.
type serverLabels struct {
	id       int64
	name     string
	provider string
}

func (l serverLabels) pairs(extra ...string) []string {
	return append([]string{"server_id", strconv.FormatInt(l.id, 10), "server_name", l.name, "provider", l.provider}, extra...)
}

// Write renders every metric.
func (c *Collector) Write(ctx context.Context, w io.Writer) error {
	e := promtext.NewExposition()
	collectorOK := e.Gauge("waywatch_metrics_collector_success",
		"1 when the collector's last read succeeded, 0 when it failed (its metrics are then missing)")

	c.writeProcess(e)

	list, err := c.servers.List(ctx)
	ok := err == nil
	if err != nil {
		c.log.Warn("metrics: list servers", "err", err)
	}
	collectorOK.Add(b2f(ok), "collector", "servers")
	labels := map[int64]serverLabels{}
	for _, s := range list {
		labels[s.ID] = serverLabels{s.ID, s.Name, string(s.Provider)}
	}
	c.writeServers(e, list, labels)
	c.writeProviderOperations(e, labels)
	c.writeStreams(e, labels)

	snap, err := c.dbValues(ctx, list)
	if err != nil {
		c.log.Warn("metrics: database values", "err", err)
	}
	if snap != nil {
		for name, ok := range snap.ok {
			collectorOK.Add(b2f(ok), "collector", name)
		}
		c.writeDB(e, snap, labels)
	}

	itOK := c.writeIntegrations(ctx, e)
	collectorOK.Add(b2f(itOK), "collector", "integrations")

	_, err = e.WriteTo(w)
	return err
}

func (c *Collector) writeProviderOperations(e *promtext.Exposition, labels map[int64]serverLabels) {
	if c.providers == nil {
		return
	}
	operations := e.Counter("waywatch_provider_operations_total",
		"Completed provider operations observed through httpx.Client or adapter local readers; excludes direct HTTP, websocket frames and individual SQL statements")
	durations := e.Family("waywatch_provider_operation_duration_seconds", "histogram",
		"End-to-end duration of an observed provider operation; local_db catalog attempts can include nested API enrichment, which is also counted separately")
	for _, sample := range c.providers.snapshot() {
		label, ok := labels[sample.serverID]
		if !ok || label.provider != string(sample.provider) {
			continue
		}
		pairs := label.pairs("operation", sample.key.operation, "source", string(sample.key.source), "outcome", sample.key.outcome)
		operations.Add(float64(sample.count), pairs...)
		durations.AddHistogram(sample.sum, sample.count, providerDurationBuckets, sample.buckets, pairs...)
	}
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func ms2s(ms int64) float64 { return float64(ms) / 1000 }

// ---------------------------------------------------------------- process

func (c *Collector) writeProcess(e *promtext.Exposition) {
	e.Gauge("waywatch_build_info", "Waywatch build information; always 1").
		Add(1, "version", c.version, "goversion", runtime.Version())
	if !c.started.IsZero() {
		e.Gauge("process_start_time_seconds", "Start time of the process since the Unix epoch in seconds").
			Add(float64(c.started.UnixNano()) / 1e9)
	}
	e.Gauge("go_goroutines", "Number of goroutines that currently exist").Add(float64(runtime.NumGoroutine()))
	e.Gauge("go_threads", "Number of OS threads created").Add(float64(pprof.Lookup("threadcreate").Count()))
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	e.Gauge("go_memstats_alloc_bytes", "Number of bytes allocated in heap objects and still in use").Add(float64(ms.Alloc))
	e.Gauge("go_memstats_heap_inuse_bytes", "Number of bytes in in-use heap spans").Add(float64(ms.HeapInuse))
	e.Gauge("go_memstats_sys_bytes", "Number of bytes obtained from the operating system").Add(float64(ms.Sys))
	if ms.LastGC > 0 {
		e.Gauge("go_memstats_last_gc_time_seconds", "Time the last garbage collection finished, since the Unix epoch in seconds").
			Add(float64(ms.LastGC) / 1e9)
	}
	e.Counter("waywatch_go_gc_cycles_total", "Completed garbage collection cycles").Add(float64(ms.NumGC))
	if c.dbPath != "" {
		var size int64
		found := false
		for _, p := range []string{c.dbPath, c.dbPath + "-wal"} {
			if fi, err := os.Stat(p); err == nil {
				size += fi.Size()
				found = true
			}
		}
		if found {
			e.Gauge("waywatch_database_size_bytes", "Size of the SQLite database file plus its write-ahead log").Add(float64(size))
		}
	}
}

// ---------------------------------------------------------------- servers and live sessions

func (c *Collector) writeServers(e *promtext.Exposition, list []*servers.Server, labels map[int64]serverLabels) {
	info := e.Gauge("waywatch_server_info", "Configured media server; always 1. The version label is the version the server reports")
	enabled := e.Gauge("waywatch_server_enabled", "1 when Waywatch polls this server")
	up := e.Gauge("waywatch_server_up", "1 when the latest poll reached the server, 0 when it is offline, degraded or not yet checked")
	for _, s := range list {
		l := labels[s.ID]
		info.Add(1, l.pairs("version", s.Version)...)
		enabled.Add(b2f(s.Enabled), l.pairs()...)
		if s.Enabled {
			up.Add(b2f(s.Status == "online"), l.pairs()...)
		}
	}
}

var (
	playStates  = []providers.PlayState{providers.StatePlaying, providers.StatePaused, providers.StateUnknown}
	playMethods = []providers.PlayMethod{providers.MethodDirectPlay, providers.MethodDirectStream, providers.MethodTranscode, providers.MethodUnknown}
)

// sessionBitrate is the delivered bitrate: the output bitrate when the
// server reports one (transcodes), otherwise the source bitrate. It matches
// the bandwidth notification trigger.
func sessionBitrate(s providers.Session) int64 {
	if s.Output != nil && s.Output.Bitrate > 0 {
		return s.Output.Bitrate
	}
	return s.Source.Bitrate
}

func (c *Collector) writeStreams(e *promtext.Exposition, labels map[int64]serverLabels) {
	if c.tracker == nil {
		return
	}
	streams := e.Gauge("waywatch_streams", "Current streams by playback state and play method (from the latest poll)")
	bw := e.Gauge("waywatch_stream_bandwidth_bits_per_second",
		"Sum of the reported bitrates of current streams: output bitrate when transcoding, source bitrate otherwise. Streams with an unknown bitrate add nothing")
	unknownBR := e.Gauge("waywatch_streams_bitrate_unknown", "Current streams whose bitrate the server does not report")
	realtime := e.Gauge("waywatch_server_realtime_connected", "1 while a push event connection to the server is open")
	observed := e.Gauge("waywatch_server_last_observed_timestamp_seconds", "Time of the latest successful session poll since the Unix epoch")
	for _, snap := range c.tracker.Snapshots() {
		l, ok := labels[snap.ServerID]
		if !ok {
			continue
		}
		counts := map[[2]string]int{}
		var bits int64
		unknown := 0
		for _, ls := range snap.Sessions {
			st := ls.State
			if st != providers.StatePlaying && st != providers.StatePaused {
				st = providers.StateUnknown
			}
			m := ls.Method
			switch m {
			case providers.MethodDirectPlay, providers.MethodDirectStream, providers.MethodTranscode:
			default:
				m = providers.MethodUnknown
			}
			counts[[2]string{string(st), string(m)}]++
			if br := sessionBitrate(ls.Session); br > 0 {
				bits += br
			} else {
				unknown++
			}
		}
		for _, st := range playStates {
			for _, m := range playMethods {
				streams.Add(float64(counts[[2]string{string(st), string(m)}]), l.pairs("state", string(st), "method", string(m))...)
			}
		}
		bw.Add(float64(bits), l.pairs()...)
		unknownBR.Add(float64(unknown), l.pairs()...)
		realtime.Add(b2f(snap.Realtime), l.pairs()...)
		if !snap.ObservedAt.IsZero() {
			observed.Add(float64(snap.ObservedAt.UnixMilli())/1000, l.pairs()...)
		}
	}
}

// ---------------------------------------------------------------- database values

type pollRow struct {
	lastTS      int64
	lastOK      bool
	lastLatency sql.NullInt64
	checks1h    int64
	failed1h    int64
	hasLast     bool
}

type playsRow struct {
	server  int64
	method  string
	plays   int64
	watched int64
}

type libRow struct {
	server int64
	kind   string
	count  int64
	items  sql.NullInt64
}

type delivRow struct {
	status, kind string
	n            int64
}

type dbSnapshot struct {
	ok         map[string]bool
	polls      map[int64]pollRow
	plays      []playsRow
	libs       []libRow
	users      map[int64]int64
	deliveries []delivRow
}

// dbValues returns database-derived values, reusing them for dbTTL.
func (c *Collector) dbValues(ctx context.Context, list []*servers.Server) (*dbSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil && c.now().Sub(c.cachedAt) < dbTTL {
		return c.cached, nil
	}
	snap := &dbSnapshot{ok: map[string]bool{}, polls: map[int64]pollRow{}, users: map[int64]int64{}}
	var firstErr error
	note := func(name string, err error) {
		snap.ok[name] = err == nil
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	note("polls", c.readPolls(ctx, list, snap))
	note("plays", c.readPlays(ctx, snap))
	note("libraries", c.readLibraries(ctx, snap))
	note("notifications", c.readDeliveries(ctx, snap))
	c.cached, c.cachedAt = snap, c.now()
	return snap, firstErr
}

// readPolls reads the latest poll and the last hour's failures per server.
// Each query uses the (server_id, ts) index.
func (c *Collector) readPolls(ctx context.Context, list []*servers.Server, snap *dbSnapshot) error {
	since := c.now().Add(-time.Hour).UnixMilli()
	for _, s := range list {
		var p pollRow
		err := c.db.R.QueryRowContext(ctx, `SELECT ts, ok, latency_ms FROM server_checks WHERE server_id=? ORDER BY ts DESC LIMIT 1`, s.ID).
			Scan(&p.lastTS, &p.lastOK, &p.lastLatency)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			p.hasLast = true
		}
		if err := c.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(ok=0),0) FROM server_checks WHERE server_id=? AND ts>=?`, s.ID, since).
			Scan(&p.checks1h, &p.failed1h); err != nil {
			return err
		}
		snap.polls[s.ID] = p
	}
	return nil
}

// playTotalsQuery lists every play's server, method and watched time:
// finished plays from the covering plays_ended_stats index, active ones from
// plays_active (state is NOT NULL, so together they are every play but short attempts). The
// totals are summed in Go: with a handful of groups that is several times
// faster than SQLite's GROUP BY, which sorts every row (docs/performance.md).
const playTotalsQuery = `SELECT server_id, play_method, watched_ms FROM plays WHERE state='ended'
	UNION ALL SELECT server_id, play_method, watched_ms FROM plays WHERE state<>'ended' AND state<>'short'`

func (c *Collector) readPlays(ctx context.Context, snap *dbSnapshot) error {
	rows, err := c.db.R.QueryContext(ctx, playTotalsQuery)
	if err != nil {
		return err
	}
	defer rows.Close()
	type key struct {
		server int64
		method string
	}
	totals := map[key]*playsRow{}
	for rows.Next() {
		var k key
		var watched int64
		if err := rows.Scan(&k.server, &k.method, &watched); err != nil {
			return err
		}
		t := totals[k]
		if t == nil {
			t = &playsRow{server: k.server, method: k.method}
			totals[k] = t
		}
		t.plays++
		t.watched += watched
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range totals {
		snap.plays = append(snap.plays, *t)
	}
	// The order GROUP BY server_id, play_method gave.
	slices.SortFunc(snap.plays, func(a, b playsRow) int {
		if a.server != b.server {
			return cmp.Compare(a.server, b.server)
		}
		return strings.Compare(a.method, b.method)
	})
	urows, err := c.db.R.QueryContext(ctx, `SELECT server_id, COUNT(*) FROM media_users GROUP BY server_id`)
	if err != nil {
		return err
	}
	defer urows.Close()
	for urows.Next() {
		var id, n int64
		if err := urows.Scan(&id, &n); err != nil {
			return err
		}
		snap.users[id] = n
	}
	return urows.Err()
}

func (c *Collector) readLibraries(ctx context.Context, snap *dbSnapshot) error {
	rows, err := c.db.R.QueryContext(ctx, `SELECT server_id, kind, COUNT(*), SUM(item_count) FROM libraries GROUP BY server_id, kind`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r libRow
		if err := rows.Scan(&r.server, &r.kind, &r.count, &r.items); err != nil {
			return err
		}
		snap.libs = append(snap.libs, r)
	}
	return rows.Err()
}

func (c *Collector) readDeliveries(ctx context.Context, snap *dbSnapshot) error {
	since := c.now().Add(-24 * time.Hour).UnixMilli()
	rows, err := c.db.R.QueryContext(ctx, `SELECT status, channel_kind, COUNT(*) FROM notification_deliveries WHERE ts>=? GROUP BY status, channel_kind`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r delivRow
		if err := rows.Scan(&r.status, &r.kind, &r.n); err != nil {
			return err
		}
		snap.deliveries = append(snap.deliveries, r)
	}
	return rows.Err()
}

// knownLibraryKinds bounds the library_kind label.
var knownLibraryKinds = map[string]bool{"movies": true, "tvshows": true, "music": true, "books": true, "mixed": true, "other": true}

// knownMethods bounds the method label of plays.
var knownMethods = map[string]bool{"direct_play": true, "direct_stream": true, "transcode": true, "unknown": true}

func (c *Collector) writeDB(e *promtext.Exposition, snap *dbSnapshot, labels map[int64]serverLabels) {
	if snap.ok["polls"] {
		lastOK := e.Gauge("waywatch_server_last_poll_success", "1 when the latest session poll of the server succeeded")
		lastTS := e.Gauge("waywatch_server_last_poll_timestamp_seconds", "Time of the latest session poll since the Unix epoch, successful or not")
		lastDur := e.Gauge("waywatch_server_last_poll_duration_seconds", "Duration of the latest session poll, when it succeeded")
		checks := e.Gauge("waywatch_server_polls_last_hour", "Session polls of the server in the last hour")
		failed := e.Gauge("waywatch_server_poll_failures_last_hour", "Failed session polls of the server in the last hour")
		for id, p := range snap.polls {
			l, ok := labels[id]
			if !ok {
				continue
			}
			if p.hasLast {
				lastOK.Add(b2f(p.lastOK), l.pairs()...)
				lastTS.Add(ms2s(p.lastTS), l.pairs()...)
				if p.lastOK && p.lastLatency.Valid {
					lastDur.Add(ms2s(p.lastLatency.Int64), l.pairs()...)
				}
			}
			checks.Add(float64(p.checks1h), l.pairs()...)
			failed.Add(float64(p.failed1h), l.pairs()...)
		}
	}
	if snap.ok["plays"] {
		plays := e.Counter("waywatch_plays_total", "Plays recorded in Waywatch's history, by play method (includes imported plays; decreases if history is deleted)")
		watched := e.Counter("waywatch_watched_seconds_total", "Watched time recorded in Waywatch's history, excluding pauses and skipped content")
		perServer := map[int64]int64{}
		for _, r := range snap.plays {
			l, ok := labels[r.server]
			if !ok {
				continue
			}
			m := r.method
			if !knownMethods[m] {
				m = "unknown"
			}
			plays.Add(float64(r.plays), l.pairs("method", m)...)
			perServer[r.server] += r.watched
		}
		for id, ms := range perServer {
			watched.Add(ms2s(ms), labels[id].pairs()...)
		}
		users := e.Gauge("waywatch_media_users", "Media server user accounts known to Waywatch")
		for id, n := range snap.users {
			if l, ok := labels[id]; ok {
				users.Add(float64(n), l.pairs()...)
			}
		}
	}
	if snap.ok["libraries"] {
		libs := e.Gauge("waywatch_libraries", "Libraries by kind")
		items := e.Gauge("waywatch_library_items", "Items in the server's libraries by library kind, as reported at the last inventory sync (libraries with an unknown count are left out)")
		agg := map[int64]map[string][2]int64{}
		for _, r := range snap.libs {
			if _, ok := labels[r.server]; !ok {
				continue
			}
			k := r.kind
			if !knownLibraryKinds[k] {
				k = "other"
			}
			if agg[r.server] == nil {
				agg[r.server] = map[string][2]int64{}
			}
			v := agg[r.server][k]
			v[0] += r.count
			if r.items.Valid {
				v[1] += r.items.Int64
			}
			agg[r.server][k] = v
		}
		for id, kinds := range agg {
			for k, v := range kinds {
				libs.Add(float64(v[0]), labels[id].pairs("library_kind", k)...)
				items.Add(float64(v[1]), labels[id].pairs("library_kind", k)...)
			}
		}
	}
	if snap.ok["notifications"] {
		d := e.Gauge("waywatch_notification_deliveries_last_24h", "Notification delivery decisions in the last 24 hours by status and channel kind")
		for _, r := range snap.deliveries {
			d.Add(float64(r.n), "status", r.status, "channel_kind", r.kind)
		}
	}
}

// ---------------------------------------------------------------- integrations

var integrationStatuses = []integrations.Health{integrations.HealthOK, integrations.HealthWarning, integrations.HealthError, integrations.HealthUnknown}

func (c *Collector) writeIntegrations(ctx context.Context, e *promtext.Exposition) bool {
	if c.integrations == nil {
		return true
	}
	list, err := c.integrations.List(ctx)
	if err != nil {
		c.log.Warn("metrics: list integrations", "err", err)
		return false
	}
	info := e.Gauge("waywatch_integration_info", "Configured integration; always 1. The version label is the version the service reports")
	enabled := e.Gauge("waywatch_integration_enabled", "1 when Waywatch checks this integration periodically")
	up := e.Gauge("waywatch_integration_up", "1 when the latest check reached the service and was authorised")
	status := e.Gauge("waywatch_integration_status", "1 for the integration's current status (ok, warning, error or unknown), 0 for the others")
	checked := e.Gauge("waywatch_integration_last_check_timestamp_seconds", "Time of the latest check since the Unix epoch")
	dur := e.Gauge("waywatch_integration_last_check_duration_seconds", "Duration of the latest check")
	// Declare statistic families in catalogue order so the output is stable.
	statFams := map[integrations.StatKey]*promtext.Fam{}
	for _, s := range integrations.Stats() {
		statFams[s.Key] = e.Gauge("waywatch_integration_"+string(s.Key), s.Help)
	}
	for _, it := range list {
		l := []string{"integration_id", strconv.FormatInt(it.ID, 10), "integration_name", it.Name, "kind", string(it.Kind)}
		info.Add(1, append(l[:6:6], "version", it.State.Version)...)
		enabled.Add(b2f(it.Enabled), l...)
		if !it.Enabled {
			continue
		}
		up.Add(b2f(it.State.Up), l...)
		for _, s := range integrationStatuses {
			status.Add(b2f(it.State.Status == s), append(l[:6:6], "status", string(s))...)
		}
		if it.State.CheckedAt != nil {
			checked.Add(ms2s(*it.State.CheckedAt), l...)
		}
		if it.State.DurationMS != nil {
			dur.Add(ms2s(*it.State.DurationMS), l...)
		}
		if !it.State.Up {
			continue // last known values are not current
		}
		for _, s := range integrations.Stats() {
			if v, ok := it.State.Stats[s.Key]; ok {
				statFams[s.Key].Add(v, l...)
			}
		}
	}
	return true
}
