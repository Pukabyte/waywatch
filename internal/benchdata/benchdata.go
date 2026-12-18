// Package benchdata generates SYNTHETIC benchmark data for Waywatch's
// performance tests (docs/performance.md).
//
// Everything it writes is made up: server, user, device and title names are
// generated ("Synthetic server 1", "bench-user-0042", "Synthetic Film 0137")
// and no row describes real playback. It exists only to measure query and
// write performance on large, realistically shaped tables. Product code never
// imports it; only _test.go files and the tools under scripts/ do. Never use
// it for demo, sample or seed data.
//
// Every generated database carries a settings row with the key
// SettingKey that labels it as synthetic and records the generation time,
// so a benchmark database can always be told apart from a real one.
package benchdata

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/rollups"
)

// SettingKey labels a database as synthetic benchmark data.
const SettingKey = "benchdata.synthetic"

// Spec describes a synthetic dataset. Zero fields take the defaults of
// DefaultSpec.
type Spec struct {
	Servers            int     // media servers
	UsersPerServer     int     // media users per server
	DevicesPerUser     float64 // average devices per user (at least one)
	LibrariesPerServer int
	Plays              int     // finished plays in total
	ActivePlays        int     // plays left in progress (state playing/paused)
	Days               int     // history spans this many days ending at Now
	EventsPerPlay      float64 // average timeline events per play (at least start and stop)
	ChecksPerDay       int     // server_checks rows per server per day, for the last min(Days, 90) days
	Seed               uint64
	// Now is the end of the generated history; zero means time.Now().
	Now time.Time
	// EnableServers marks the generated servers enabled. They have no usable
	// credentials, so a running Waywatch would poll them and fail; leave it
	// false when the database is used by a running server.
	EnableServers bool
}

// DefaultSpec returns a spec with realistic proportions for the given number
// of plays: a handful of servers, a few hundred users per server and about
// three years of history.
func DefaultSpec(plays int) Spec {
	s := Spec{Plays: plays}
	s.fill()
	return s
}

func (s *Spec) fill() {
	if s.Servers <= 0 {
		s.Servers = 5
	}
	if s.UsersPerServer <= 0 {
		s.UsersPerServer = 200
	}
	if s.DevicesPerUser <= 0 {
		s.DevicesPerUser = 2.2
	}
	if s.LibrariesPerServer <= 0 {
		s.LibrariesPerServer = 6
	}
	if s.Days <= 0 {
		s.Days = 3 * 365
	}
	if s.EventsPerPlay < 2 {
		s.EventsPerPlay = 4
	}
	if s.ChecksPerDay <= 0 {
		s.ChecksPerDay = 288 // one every 5 minutes
	}
	if s.Seed == 0 {
		s.Seed = 1
	}
	if s.Now.IsZero() {
		s.Now = time.Now()
	}
}

// Key identifies the dataset shape (not Now), for caching generated files.
func (s Spec) Key() string {
	s.fill()
	return fmt.Sprintf("s%d-u%d-d%g-l%d-p%d-a%d-days%d-e%g-c%d-seed%d-en%t", s.Servers, s.UsersPerServer, s.DevicesPerUser,
		s.LibrariesPerServer, s.Plays, s.ActivePlays, s.Days, s.EventsPerPlay, s.ChecksPerDay, s.Seed, s.EnableServers)
}

// Result summarises a generated dataset.
type Result struct {
	Spec      Spec    `json:"spec"`
	Now       int64   `json:"now"` // Unix ms; the end of the generated history
	ServerIDs []int64 `json:"server_ids"`
	Users     int64   `json:"users"`
	Devices   int64   `json:"devices"`
	Plays     int64   `json:"plays"`
	Events    int64   `json:"events"`
	Checks    int64   `json:"checks"`
	Synthetic bool    `json:"synthetic"` // always true
	Note      string  `json:"note"`
}

// NowTime returns the end of the generated history.
func (r *Result) NowTime() time.Time { return time.UnixMilli(r.Now) }

// Load returns the label of a generated database, or nil if db was not
// produced by this package.
func Load(ctx context.Context, db *database.DB) (*Result, error) {
	var raw string
	err := db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Result
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ---------------------------------------------------------------- vocabulary

var (
	providerNames = []string{"jellyfin", "emby", "silo", "plex"}
	clients       = []struct {
		name    string
		weight  float64
		devices []string
	}{
		{"Jellyfin Web", 18, []string{"Firefox", "Chrome", "Edge", "Safari"}},
		{"Jellyfin Android TV", 14, []string{"Shield TV", "Chromecast with Google TV", "Bravia"}},
		{"Infuse", 10, []string{"Apple TV", "iPad"}},
		{"Swiftfin", 7, []string{"iPhone", "iPad"}},
		{"Jellyfin Media Player", 8, []string{"Desktop"}},
		{"Emby Theater", 8, []string{"Living room PC"}},
		{"Emby for Android", 9, []string{"Pixel", "Galaxy"}},
		{"Roku", 9, []string{"Roku Ultra", "Roku Express"}},
		{"Kodi", 6, []string{"LibreELEC box"}},
		{"Silo Web", 6, []string{"Firefox", "Chrome"}},
		{"Finamp", 5, []string{"Pixel", "iPhone"}},
	}
	libraryKinds  = []string{"movies", "tvshows", "music", "movies", "tvshows", "mixed", "books", "other"}
	videoCodecs   = []string{"h264", "h264", "h264", "hevc", "hevc", "av1", "mpeg2video", "vc1"}
	audioCodecs   = []string{"aac", "ac3", "eac3", "dts", "truehd", "flac", "opus"}
	containers    = []string{"mkv", "mkv", "mp4", "mkv", "ts", "avi"}
	transcodeWhy  = []string{"ContainerNotSupported", "VideoCodecNotSupported", "AudioCodecNotSupported", "ContainerBitrateExceedsLimit", "SubtitleCodecNotSupported", "VideoRangeTypeNotSupported", "AudioChannelsNotSupported", "DirectPlayError"}
	resolutions   = [][2]int{{3840, 2160}, {1920, 1080}, {1920, 1080}, {1920, 1080}, {1280, 720}, {1280, 720}, {720, 480}, {720, 576}}
	outcomeTable  = []struct{ outcome, reason string }{{"completed", "stopped"}, {"abandoned", "stopped"}, {"interrupted", "server_offline"}, {"estimated", "app_restart"}}
	outcomeWeight = []float64{55, 35, 6, 4}
	// hourWeight is a diurnal viewing curve (local hour 0..23): low overnight,
	// rising through the afternoon, peaking in the evening.
	hourWeight = []float64{3, 1.5, 0.8, 0.5, 0.4, 0.4, 0.6, 1, 1.5, 2, 2.5, 3, 3.5, 3.5, 3.5, 4, 5, 6.5, 8.5, 10, 10, 9, 7, 5}
)

// zipf draws 0..n-1 with a Zipf-like skew (s ~ 1.1): a few entries are very
// popular, most are rare.
type zipf struct{ cdf []float64 }

func newZipf(n int, s float64) *zipf {
	z := &zipf{cdf: make([]float64, n)}
	var sum float64
	for i := 0; i < n; i++ {
		sum += 1 / math.Pow(float64(i+1), s)
		z.cdf[i] = sum
	}
	for i := range z.cdf {
		z.cdf[i] /= sum
	}
	return z
}

func (z *zipf) draw(r *rand.Rand) int {
	u := r.Float64()
	lo, hi := 0, len(z.cdf)-1
	for lo < hi {
		m := (lo + hi) / 2
		if z.cdf[m] < u {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

func weighted(r *rand.Rand, w []float64) int {
	var sum float64
	for _, x := range w {
		sum += x
	}
	u := r.Float64() * sum
	for i, x := range w {
		if u < x {
			return i
		}
		u -= x
	}
	return len(w) - 1
}

// ---------------------------------------------------------------- generation

type user struct {
	id      int64
	remote  string
	name    string
	devices []device
}

type device struct {
	id      int64
	name    string
	client  string
	version string
}

type item struct {
	remote   string
	kind     string // movie, episode, track
	title    string
	series   string
	season   int
	episode  int
	year     int
	library  string
	duration int64
	width    int
	height   int
	vcodec   string
	acodec   string
	bitrate  int64
	cont     string
	hdr      string
}

type serverData struct {
	id        int64
	users     []user
	userZipf  *zipf
	items     []item
	itemZipf  *zipf
	libraries []string
}

// Generate fills db (normally freshly migrated and empty) with a synthetic
// dataset. Rows are written through the writer connection in large
// transactions; this is far faster than the product's write path and is not
// a measure of it.
func Generate(ctx context.Context, db *database.DB, spec Spec) (*Result, error) {
	spec.fill()
	r := rand.New(rand.NewPCG(spec.Seed, spec.Seed^0x9e3779b97f4a7c15))
	now := spec.Now.UnixMilli()
	res := &Result{Spec: spec, Now: now, Synthetic: true,
		Note: "Synthetic benchmark data generated by internal/benchdata. Not real playback history."}

	tx, err := db.W.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	servers := make([]*serverData, spec.Servers)
	enabled := 0
	if spec.EnableServers {
		enabled = 1
	}
	for i := range servers {
		sd := &serverData{}
		prov := providerNames[i%len(providerNames)]
		created := now - int64(spec.Days+30)*86400000
		res2, err := tx.ExecContext(ctx, `INSERT INTO servers(name,provider,url,credential_enc,enabled,remote_id,remote_name,version,capabilities,status,last_seen_at,status_changed_at,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("Synthetic server %d", i+1), prov, fmt.Sprintf("http://synthetic-%d.invalid", i+1),
			[]byte("synthetic benchmark data; not a real credential"), enabled,
			fmt.Sprintf("synthetic-%d", i+1), fmt.Sprintf("Synthetic server %d", i+1), "10.10.7", `{}`, "online", now, created, created, now)
		if err != nil {
			return nil, err
		}
		sd.id, _ = res2.LastInsertId()
		res.ServerIDs = append(res.ServerIDs, sd.id)
		if err := genInventory(ctx, tx, r, sd, spec, now, res); err != nil {
			return nil, err
		}
		servers[i] = sd
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if err := genPlays(ctx, db, r, servers, spec, now, res); err != nil {
		return nil, err
	}
	if err := genChecks(ctx, db, r, servers, spec, now, res); err != nil {
		return nil, err
	}
	// Bring the play rollups up to date, as the running server's rollup
	// worker would shortly after these plays ended.
	if _, err := rollups.Refresh(ctx, db, spec.Now); err != nil {
		return nil, err
	}
	label, _ := json.Marshal(res)
	if _, err := db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, SettingKey, string(label), now); err != nil {
		return nil, err
	}
	// No ANALYZE: Waywatch never runs it, so query plans here must match
	// what a real installation (without sqlite_stat1) gets.
	return res, nil
}

func genInventory(ctx context.Context, tx *sql.Tx, r *rand.Rand, sd *serverData, spec Spec, now int64, res *Result) error {
	first := now - int64(spec.Days)*86400000
	for l := 0; l < spec.LibrariesPerServer; l++ {
		kind := libraryKinds[l%len(libraryKinds)]
		remote := fmt.Sprintf("lib-%d-%d", sd.id, l)
		sd.libraries = append(sd.libraries, remote)
		if _, err := tx.ExecContext(ctx, `INSERT INTO libraries(server_id,remote_id,name,kind,item_count,updated_at) VALUES(?,?,?,?,?,?)`,
			sd.id, remote, fmt.Sprintf("Synthetic %s %d", kind, l+1), kind, 500+r.IntN(20000), now); err != nil {
			return err
		}
	}
	for u := 0; u < spec.UsersPerServer; u++ {
		us := user{remote: fmt.Sprintf("u-%d-%d", sd.id, u), name: fmt.Sprintf("bench-user-%04d", u)}
		res2, err := tx.ExecContext(ctx, `INSERT INTO media_users(server_id,remote_id,name,is_admin,first_seen_at,last_seen_at,last_activity_at) VALUES(?,?,?,?,?,?,?)`,
			sd.id, us.remote, us.name, b2i(u == 0), first, now, now)
		if err != nil {
			return err
		}
		us.id, _ = res2.LastInsertId()
		res.Users++
		nd := 1 + int(r.ExpFloat64()*(spec.DevicesPerUser-1))
		if nd > 8 {
			nd = 8
		}
		for d := 0; d < nd; d++ {
			c := clients[weighted(r, clientWeights())]
			dv := device{name: c.devices[r.IntN(len(c.devices))], client: c.name, version: fmt.Sprintf("10.%d.%d", 8+r.IntN(3), r.IntN(12))}
			res3, err := tx.ExecContext(ctx, `INSERT INTO devices(server_id,remote_id,name,client,app_version,last_user_id,first_seen_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?)`,
				sd.id, fmt.Sprintf("dev-%d-%d-%d", sd.id, u, d), dv.name, dv.client, dv.version, us.id, first, now)
			if err != nil {
				return err
			}
			dv.id, _ = res3.LastInsertId()
			us.devices = append(us.devices, dv)
			res.Devices++
		}
		sd.users = append(sd.users, us)
	}
	sd.userZipf = newZipf(len(sd.users), 1.05)

	// Catalogue: films, series with episodes, and music tracks.
	movies, series, tracks := 1500, 120, 3000
	for i := 0; i < movies; i++ {
		res := resolutions[r.IntN(len(resolutions))]
		sd.items = append(sd.items, item{remote: fmt.Sprintf("m-%d-%d", sd.id, i), kind: "movie", title: fmt.Sprintf("Synthetic Film %04d", i),
			year: 1960 + r.IntN(66), library: sd.libraries[0], duration: int64(80+r.IntN(80)) * 60000, width: res[0], height: res[1],
			vcodec: videoCodecs[r.IntN(len(videoCodecs))], acodec: audioCodecs[r.IntN(len(audioCodecs))],
			bitrate: int64(2+r.IntN(60)) * 1_000_000, cont: containers[r.IntN(len(containers))], hdr: hdrFor(r, res[1])})
	}
	for s := 0; s < series; s++ {
		seasons := 1 + r.IntN(6)
		res := resolutions[r.IntN(len(resolutions))]
		vc := videoCodecs[r.IntN(len(videoCodecs))]
		for se := 1; se <= seasons; se++ {
			for ep := 1; ep <= 8+r.IntN(5); ep++ {
				sd.items = append(sd.items, item{remote: fmt.Sprintf("e-%d-%d-%d-%d", sd.id, s, se, ep), kind: "episode",
					title: fmt.Sprintf("Episode %d", ep), series: fmt.Sprintf("Synthetic Series %03d", s), season: se, episode: ep,
					year: 1990 + r.IntN(36), library: sd.libraries[1%len(sd.libraries)], duration: int64(22+r.IntN(40)) * 60000,
					width: res[0], height: res[1], vcodec: vc, acodec: audioCodecs[r.IntN(len(audioCodecs))],
					bitrate: int64(2+r.IntN(25)) * 1_000_000, cont: containers[r.IntN(len(containers))], hdr: hdrFor(r, res[1])})
			}
		}
	}
	for i := 0; i < tracks; i++ {
		sd.items = append(sd.items, item{remote: fmt.Sprintf("t-%d-%d", sd.id, i), kind: "track", title: fmt.Sprintf("Synthetic Track %04d", i),
			series: "", year: 1960 + r.IntN(66), library: sd.libraries[2%len(sd.libraries)], duration: int64(150+r.IntN(240)) * 1000,
			acodec: []string{"flac", "mp3", "aac", "opus"}[r.IntN(4)], bitrate: int64(128+r.IntN(1200)) * 1000, cont: "flac"})
	}
	// Shuffle so popularity is not tied to generation order.
	r.Shuffle(len(sd.items), func(i, j int) { sd.items[i], sd.items[j] = sd.items[j], sd.items[i] })
	sd.itemZipf = newZipf(len(sd.items), 1.0)
	return nil
}

func clientWeights() []float64 {
	w := make([]float64, len(clients))
	for i, c := range clients {
		w[i] = c.weight
	}
	return w
}

func hdrFor(r *rand.Rand, height int) string {
	if height >= 2000 && r.IntN(2) == 0 {
		return []string{"HDR10", "DOVI", "HDR10+"}[r.IntN(3)]
	}
	return ""
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const playInsert = `INSERT INTO plays(id,server_id,remote_session_id,media_user_id,device_id,user_name,
	item_remote_id,item_type,title,series_title,season_number,episode_number,year,library_remote_id,
	client,device_name,app_version,ip_address,is_remote,
	started_at,stopped_at,last_seen_at,media_duration_ms,
	start_position_ms,last_position_ms,max_position_ms,watched_ms,paused_ms,pause_count,seek_count,
	play_method,video_decision,audio_decision,transcode_reasons,hw_accel,container,
	source_video_codec,source_audio_codec,source_width,source_height,source_bitrate,source_hdr,
	stream_video_codec,stream_audio_codec,stream_width,stream_height,stream_bitrate,
	subtitle_codec,subtitle_burn_in,est_bytes,bandwidth_measured,state,outcome,end_reason,completion_pct,source,provenance)
	VALUES(?,?,?,?,?,?, ?,?,?,?,?,?,?,?, ?,?,?,?,?, ?,?,?,?, ?,?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?, ?,?,?,?,?,?,?,?,?,?)`

const eventInsert = `INSERT INTO play_events(play_id,ts,kind,position_ms,details) VALUES(?,?,?,?,?)`

const sampleInsert = `INSERT INTO diag_play_samples(play_id,server_id,first_ts,last_ts,samples,speed_samples,slow_samples,min_speed,sum_speed,
	slow_first_ts,slow_last_ts,lead_samples,min_lead_ms,max_cpu,hw_accel) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// paddingMS keeps generated finished plays (including pauses) before Now.
const paddingMS = 2 * 3600000

// batchRows is how many plays are written per transaction.
const batchRows = 20000

type writer struct {
	ctx    context.Context
	db     *database.DB
	tx     *sql.Tx
	play   *sql.Stmt
	event  *sql.Stmt
	sample *sql.Stmt
	n      int
}

func (w *writer) begin() error {
	tx, err := w.db.W.BeginTx(w.ctx, nil)
	if err != nil {
		return err
	}
	w.tx = tx
	if w.play, err = tx.PrepareContext(w.ctx, playInsert); err != nil {
		return err
	}
	if w.event, err = tx.PrepareContext(w.ctx, eventInsert); err != nil {
		return err
	}
	w.sample, err = tx.PrepareContext(w.ctx, sampleInsert)
	return err
}

func (w *writer) commit() error {
	if w.tx == nil {
		return nil
	}
	err := w.tx.Commit()
	w.tx = nil
	return err
}

func (w *writer) tick() error {
	w.n++
	if w.n%batchRows != 0 {
		return nil
	}
	if err := w.commit(); err != nil {
		return err
	}
	return w.begin()
}

func genPlays(ctx context.Context, db *database.DB, r *rand.Rand, servers []*serverData, spec Spec, now int64, res *Result) error {
	// Bulk loading only: a large page cache and no fsync per commit on the
	// single writer connection. Restored afterwards.
	if _, err := db.W.ExecContext(ctx, `PRAGMA cache_size=-262144`); err != nil {
		return err
	}
	if _, err := db.W.ExecContext(ctx, `PRAGMA synchronous=OFF`); err != nil {
		return err
	}
	defer func() {
		_, _ = db.W.ExecContext(context.WithoutCancel(ctx), `PRAGMA synchronous=NORMAL`)
		_, _ = db.W.ExecContext(context.WithoutCancel(ctx), `PRAGMA cache_size=-2000`)
	}()
	w := &writer{ctx: ctx, db: db}
	if err := w.begin(); err != nil {
		return err
	}
	defer func() {
		if w.tx != nil {
			_ = w.tx.Rollback()
		}
	}()
	// Servers differ in size: the first carries the most traffic.
	serverW := make([]float64, len(servers))
	for i := range serverW {
		serverW[i] = 1 / float64(i+1)
	}
	span := int64(spec.Days) * 86400000
	start := now - span
	total := spec.Plays + spec.ActivePlays
	// Start times first, sorted, so row ids grow with time as they do in a
	// real database (and index inserts are mostly appends). Plays grow over
	// time (libraries and audiences grow): density rises linearly from 0.5x
	// to 1.5x across the span; hours follow a diurnal curve (UTC stands in
	// for local time).
	starts := make([]int64, spec.Plays)
	for i := range starts {
		f := math.Sqrt(0.25+2*r.Float64()) - 0.5 // inverse CDF of density 0.5+x on [0,1]
		day := start + int64(f*float64(span))/86400000*86400000
		starts[i] = day + int64(weighted(r, hourWeight))*3600000 + r.Int64N(3600000)
	}
	slices.Sort(starts)
	for i := 0; i < total; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		active := i >= spec.Plays
		sd := servers[weighted(r, serverW)]
		u := &sd.users[sd.userZipf.draw(r)]
		dv := u.devices[r.IntN(len(u.devices))]
		it := &sd.items[sd.itemZipf.draw(r)]

		var startedAt int64
		if active {
			startedAt = now - int64(r.IntN(int(min(it.duration, 3600000)))+1)
		} else {
			startedAt = starts[i]
			if startedAt >= now-it.duration-paddingMS {
				// Too recent to have finished: end just before now instead.
				startedAt = now - it.duration - paddingMS
			}
		}

		method := "direct_play"
		switch x := r.Float64(); {
		case it.kind == "track" && x < 0.9:
		case x < 0.65:
		case x < 0.77:
			method = "direct_stream"
		default:
			method = "transcode"
		}
		vdec, adec, reasons, hw := "", "", "[]", ""
		sw, sh := it.width, it.height
		ow, oh, obr, ovc, oac := it.width, it.height, it.bitrate, it.vcodec, it.acodec
		switch method {
		case "direct_play":
			if it.kind != "track" {
				vdec = "direct"
			}
			adec = "direct"
		case "direct_stream":
			if it.kind != "track" {
				vdec = "copy"
			}
			adec = "transcode"
			oac = "aac"
			reasons = `["AudioCodecNotSupported"]`
		case "transcode":
			if it.kind != "track" {
				vdec = "transcode"
				if it.height > 720 && r.IntN(2) == 0 {
					ow, oh = 1280, 720
				}
				ovc = "h264"
			}
			adec = []string{"copy", "transcode"}[r.IntN(2)]
			n := 1 + r.IntN(2)
			rs := make([]string, 0, n)
			for k := 0; k < n; k++ {
				rs = append(rs, transcodeWhy[r.IntN(len(transcodeWhy))])
			}
			b, _ := json.Marshal(rs)
			reasons = string(b)
			hw = []string{"", "vaapi", "qsv", "nvenc"}[r.IntN(4)]
			obr = min(obr, int64(4+r.IntN(16))*1_000_000)
		}

		oc := weighted(r, outcomeWeight)
		completion := 0.05 + 0.4*r.Float64()
		if outcomeTable[oc].outcome == "completed" {
			completion = 0.92 + 0.08*r.Float64()
		}
		startPos := int64(0)
		if r.IntN(5) == 0 {
			startPos = int64(float64(it.duration) * 0.3 * r.Float64())
		}
		lastPos := max(startPos, int64(float64(it.duration)*completion))
		watched := lastPos - startPos
		paused := int64(0)
		pauses := 0
		if r.IntN(3) == 0 {
			pauses = 1 + r.IntN(3)
			paused = int64(pauses) * (30000 + r.Int64N(600000))
		}
		seeks := r.IntN(3)
		stopped := startedAt + watched + paused
		lastSeen := stopped

		var stoppedAt, outcome, completionPct, estBytes any
		state := "ended"
		endReason := outcomeTable[oc].reason
		if active {
			state = []string{"playing", "playing", "playing", "paused"}[r.IntN(4)]
			watched = now - startedAt
			lastPos = startPos + watched
			lastSeen = now
			endReason = ""
			paused, pauses = 0, 0
		} else {
			stoppedAt = stopped
			outcome = outcomeTable[oc].outcome
			completionPct = math.Round(float64(lastPos)/float64(it.duration)*1000) / 10
		}
		if obr > 0 {
			estBytes = obr / 8 * watched / 1000
		}
		var vcodec, svcodec any = it.vcodec, ovc
		var swA, shA, owA, ohA any
		if it.kind != "track" {
			swA, shA, owA, ohA = sw, sh, ow, oh
		} else {
			vcodec, svcodec = "", ""
		}
		var season, episode any
		if it.kind == "episode" {
			season, episode = it.season, it.episode
		}
		ip := fmt.Sprintf("10.%d.%d.%d", sd.id%250, r.IntN(250), 1+r.IntN(250))
		remote := r.IntN(3) == 0
		if remote {
			ip = fmt.Sprintf("198.51.100.%d", 1+r.IntN(250)) // documentation range (RFC 5737)
		}
		id := int64(i + 1)
		if _, err := w.play.ExecContext(ctx, id, sd.id, "s-"+strconv.FormatInt(id, 36), u.id, dv.id, u.name,
			it.remote, it.kind, it.title, it.series, season, episode, it.year, it.library,
			dv.client, dv.name, dv.version, ip, remote,
			startedAt, stoppedAt, lastSeen, it.duration,
			startPos, lastPos, lastPos, watched, paused, pauses, seeks,
			method, vdec, adec, reasons, hw, it.cont,
			vcodec, it.acodec, swA, shA, it.bitrate, it.hdr,
			svcodec, oac, owA, ohA, obr,
			"", nil, estBytes, 0, state, outcome, endReason, completionPct, "live", `{"estimated":false}`); err != nil {
			return fmt.Errorf("insert play: %w", err)
		}
		res.Plays++

		// Timeline: start, pauses/resumes, seeks, occasional diagnostics
		// events, stop. The count averages spec.EventsPerPlay.
		extra := int(math.Round((spec.EventsPerPlay - 2) * 2 * r.Float64()))
		ts := startedAt
		step := max((stopped-startedAt)/int64(extra+2), 1)
		if err := w.ev(id, ts, "start", startPos); err != nil {
			return err
		}
		res.Events++
		for k := 0; k < extra; k++ {
			ts += step
			kind := "pause"
			switch x := r.IntN(20); {
			case x < 8:
				if k%2 == 1 {
					kind = "resume"
				}
			case x < 15:
				kind = "seek"
			case x < 17:
				kind = "stall_suspected"
			case x < 18:
				kind = "gap"
			default:
				kind = "method_change"
			}
			if err := w.ev(id, ts, kind, startPos+(ts-startedAt)); err != nil {
				return err
			}
			res.Events++
		}
		if !active {
			if err := w.ev(id, stopped, "stop", lastPos); err != nil {
				return err
			}
			res.Events++
		}
		if method == "transcode" && it.kind != "track" && r.IntN(2) == 0 {
			samples := 5 + r.IntN(200)
			minSpeed := 0.6 + 2*r.Float64()
			slow := 0
			var slowFirst, slowLast any
			if minSpeed < 1 {
				slow = 1 + r.IntN(samples)
				slowFirst, slowLast = startedAt+step, startedAt+2*step
			}
			if _, err := w.sample.ExecContext(ctx, id, sd.id, startedAt, lastSeen, samples, samples, slow, minSpeed,
				float64(samples)*(minSpeed+0.5), slowFirst, slowLast, samples, int64(5000+r.IntN(60000)), 20+80*r.Float64(), hw); err != nil {
				return err
			}
		}
		if err := w.tick(); err != nil {
			return err
		}
	}
	return w.commit()
}

func (w *writer) ev(playID, ts int64, kind string, pos int64) error {
	_, err := w.event.ExecContext(w.ctx, playID, ts, kind, pos, "{}")
	return err
}

func genChecks(ctx context.Context, db *database.DB, r *rand.Rand, servers []*serverData, spec Spec, now int64, res *Result) error {
	days := min(spec.Days, 90)
	every := int64(86400000 / spec.ChecksPerDay)
	from := now - int64(days)*86400000
	tx, err := db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	st, err := tx.PrepareContext(ctx, `INSERT INTO server_checks(server_id,ts,ok,latency_ms,error) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	for _, sd := range servers {
		for ts := from; ts < now; ts += every {
			ok := r.IntN(500) != 0
			var lat any = 5 + r.IntN(80)
			msg := ""
			if !ok {
				lat, msg = nil, "synthetic timeout"
			}
			if _, err := st.ExecContext(ctx, sd.id, ts, ok, lat, msg); err != nil {
				return err
			}
			res.Checks++
		}
	}
	return tx.Commit()
}
