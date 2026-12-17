// Command loadtest drives a real Waywatch process over HTTP and SSE and
// reports latencies, throughput and resource use (docs/performance.md).
//
// It starts two child processes on loopback ports with a fresh temporary
// data directory:
//
//   - the Waywatch binary under test, and
//   - the fake Jellyfin TEST FIXTURE from e2e/fakejellyfin, which simulates
//     many concurrent playback sessions. It is not a media server; results
//     say nothing about compatibility with real Jellyfin.
//
// Optionally the data directory starts from a SYNTHETIC benchmark database
// written by scripts/benchgen (-db), so history and statistics queries run
// against a large table.
//
// Phases: startup (time until /api/v1/health answers), idle (no servers
// polled; resource use sampled), load (fake servers added with simulated
// sessions that churn, concurrent API clients, SSE subscribers).
//
// Only processes this tool starts are stopped, by PID.
//
// Usage:
//
//	go run ./scripts/loadtest -db ./bench-data/p1m.db -servers 50 -sessions 10 -clients 8 -sse 20 -duration 2m
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type config struct {
	waywatch, fake      string
	db                  string
	servers, sessions   int
	clients, sse        int
	settle, idle        time.Duration
	duration            time.Duration
	churn, pollInterval time.Duration
	think               time.Duration
	out                 string
	keep                bool
}

func main() {
	var c config
	flag.StringVar(&c.waywatch, "waywatch", "", "Waywatch binary to test (default: build ./cmd/waywatch)")
	flag.StringVar(&c.fake, "fake", "", "fake Jellyfin fixture binary (default: build ./e2e/fakejellyfin)")
	flag.StringVar(&c.db, "db", "", "synthetic database from scripts/benchgen to start from (copied; default: empty database)")
	flag.IntVar(&c.servers, "servers", 10, "fake media servers to add")
	flag.IntVar(&c.sessions, "sessions", 10, "simulated concurrent sessions per server")
	flag.IntVar(&c.clients, "clients", 8, "concurrent API clients (closed loop)")
	flag.IntVar(&c.sse, "sse", 10, "concurrent SSE subscribers")
	flag.DurationVar(&c.settle, "settle", 5*time.Second, "wait after startup before measuring idle")
	flag.DurationVar(&c.idle, "idle", 60*time.Second, "idle measurement before load")
	flag.DurationVar(&c.duration, "duration", time.Minute, "load phase duration")
	flag.DurationVar(&c.churn, "churn", 30*time.Second, "replace 10% of each server's sessions this often (0 = never)")
	flag.DurationVar(&c.pollInterval, "poll-interval", 10*time.Second, "Waywatch --poll-interval")
	flag.DurationVar(&c.think, "think", 0, "pause between requests of one API client")
	flag.StringVar(&c.out, "out", "", "also write the results as JSON to this file")
	flag.BoolVar(&c.keep, "keep", false, "keep the temporary directory")
	flag.Parse()
	if err := run(c); err != nil {
		log.Fatal(err)
	}
}

// ---------------------------------------------------------------- processes

type child struct {
	cmd  *exec.Cmd
	name string
	log  *os.File // closed on stop so the temporary directory can be removed
}

func (ch *child) stop() {
	if ch == nil || ch.cmd == nil || ch.cmd.Process == nil {
		return
	}
	_ = ch.cmd.Process.Kill() // our own child, by PID
	_ = ch.cmd.Wait()
	if ch.log != nil {
		_ = ch.log.Close()
	}
}

func goBuild(dir, name, pkg string) (string, error) {
	out := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", out, pkg)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return out, cmd.Run()
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func startFake(bin, logDir string) (*child, string, error) {
	cmd := exec.Command(bin, "-listen", "127.0.0.1:0", "-api-key", fakeKey)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	logf, _ := os.Create(filepath.Join(logDir, "fakejellyfin.log"))
	cmd.Stderr = logf
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	ch := &child{cmd: cmd, name: "fakejellyfin", log: logf}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		ch.stop()
		return nil, "", err
	}
	u, ok := strings.CutPrefix(strings.TrimSpace(line), "FAKE_JELLYFIN_URL=")
	if !ok {
		ch.stop()
		return nil, "", fmt.Errorf("fake: unexpected first line %q", line)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	return ch, u, nil
}

const fakeKey = "loadtest-fixture-api-key"

// ---------------------------------------------------------------- results

type latencies struct {
	mu   sync.Mutex
	byEP map[string][]time.Duration
	errs map[string]int
}

func (l *latencies) add(ep string, d time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil {
		l.errs[ep]++
		return
	}
	l.byEP[ep] = append(l.byEP[ep], d)
}

func pct(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

type epResult struct {
	Endpoint string  `json:"endpoint"`
	Count    int     `json:"count"`
	Errors   int     `json:"errors"`
	P50MS    float64 `json:"p50_ms"`
	P95MS    float64 `json:"p95_ms"`
	P99MS    float64 `json:"p99_ms"`
	MaxMS    float64 `json:"max_ms"`
}

type sample struct {
	At         time.Duration `json:"at"`
	RSS        uint64        `json:"rss_bytes"`
	CPU        time.Duration `json:"cpu"`
	HeapAlloc  float64       `json:"go_heap_alloc_bytes"`
	Goroutines float64       `json:"goroutines"`
}

type phase struct {
	Name          string  `json:"name"`
	Seconds       float64 `json:"seconds"`
	CPUPctOneCore float64 `json:"cpu_pct_of_one_core"`
	RSSAvgMiB     float64 `json:"rss_avg_mib"`
	RSSMaxMiB     float64 `json:"rss_max_mib"`
	RSSEndMiB     float64 `json:"rss_end_mib"`
	HeapMaxMiB    float64 `json:"go_heap_max_mib"`
	GoroutinesMax float64 `json:"goroutines_max"`
}

type results struct {
	Machine        string     `json:"machine"`
	Config         string     `json:"config"`
	StartupMS      float64    `json:"startup_ms"`
	Phases         []phase    `json:"phases"`
	Endpoints      []epResult `json:"endpoints"`
	Requests       int        `json:"requests"`
	RequestsPerSec float64    `json:"requests_per_second"`
	SSEEvents      int64      `json:"sse_events"`
	SSEDelayP50MS  float64    `json:"sse_observed_to_client_p50_ms"`
	SSEDelayP95MS  float64    `json:"sse_observed_to_client_p95_ms"`
	SSEDelayMaxMS  float64    `json:"sse_observed_to_client_max_ms"`
	SSEDropped     int64      `json:"sse_disconnects"`
	DBBytesBefore  int64      `json:"db_bytes_before"`
	DBBytesAfter   int64      `json:"db_bytes_after"`
	PlaysStarted   int64      `json:"plays_recorded_during_load"`
}

// ---------------------------------------------------------------- run

func run(c config) error {
	tmp, err := os.MkdirTemp("", "waywatch-loadtest-")
	if err != nil {
		return err
	}
	if !c.keep {
		defer os.RemoveAll(tmp)
	} else {
		log.Printf("keeping %s", tmp)
	}
	binDir, dataDir, logDir := filepath.Join(tmp, "bin"), filepath.Join(tmp, "data"), filepath.Join(tmp, "logs")
	for _, d := range []string{binDir, dataDir, logDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	if c.waywatch == "" {
		// Distinct names so stopping a developer's own waywatch by name
		// never ends a load test (and the other way round).
		if c.waywatch, err = goBuild(binDir, "loadtest-waywatch", "./cmd/waywatch"); err != nil {
			return fmt.Errorf("build waywatch: %w", err)
		}
	}
	if c.fake == "" {
		if c.fake, err = goBuild(binDir, "loadtest-fakejellyfin", "./e2e/fakejellyfin"); err != nil {
			return fmt.Errorf("build fake: %w", err)
		}
	}
	dbPath := filepath.Join(dataDir, "waywatch.db")
	if c.db != "" {
		if err := copyFile(c.db, dbPath); err != nil {
			return fmt.Errorf("copy database: %w", err)
		}
	}
	res := &results{Machine: fmt.Sprintf("%s/%s, %d logical CPUs, %s", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version()),
		Config: fmt.Sprintf("servers=%d sessions/server=%d clients=%d sse=%d duration=%s churn=%s poll=%s think=%s db=%q",
			c.servers, c.sessions, c.clients, c.sse, c.duration, c.churn, c.pollInterval, c.think, dbName(c.db))}
	res.DBBytesBefore = dbSize(dataDir)

	fake, fakeURL, err := startFake(c.fake, logDir)
	if err != nil {
		return fmt.Errorf("start fake: %w", err)
	}
	defer fake.stop()

	port, err := freePort()
	if err != nil {
		return err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	cmd := exec.Command(c.waywatch, "--listen", fmt.Sprintf("127.0.0.1:%d", port), "--data-dir", dataDir,
		"--poll-interval", c.pollInterval.String(), "--log-level", "info")
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "WAYWATCH_") {
			env = append(env, kv)
		}
	}
	cmd.Env = env
	wlog, _ := os.Create(filepath.Join(logDir, "waywatch.log"))
	cmd.Stdout, cmd.Stderr = wlog, wlog
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return err
	}
	ww := &child{cmd: cmd, name: "waywatch", log: wlog}
	defer ww.stop()
	pid := cmd.Process.Pid
	if err := waitHealthy(base, 60*time.Second); err != nil {
		return err
	}
	res.StartupMS = float64(time.Since(started).Microseconds()) / 1000
	log.Printf("waywatch pid %d healthy after %.0f ms at %s", pid, res.StartupMS, base)

	api, err := newClient(base)
	if err != nil {
		return err
	}

	// Idle: nothing to poll (synthetic servers are disabled) and nobody
	// signed in yet. Measured before the first sign-in because password
	// hashing (Argon2id) allocates about 64 MiB, which stays counted until
	// the next garbage collection; the Go heap is not sampled here because
	// /metrics needs a signed-in session.
	time.Sleep(c.settle)
	log.Printf("idle phase %s", c.idle)
	idle := measure(nil, pid, c.idle, nil)
	res.Phases = append(res.Phases, summarize("idle", idle, c.idle))

	if err := api.setup(); err != nil {
		return err
	}
	if err := api.send("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": true}, nil); err != nil {
		return fmt.Errorf("enable metrics: %w", err)
	}

	// Load.
	sim := &simulator{fakeURL: fakeURL, servers: c.servers, perServer: c.sessions}
	if err := sim.seed(); err != nil {
		return err
	}
	var played int64
	_ = api.playCount(&played)
	for i := 0; i < c.servers; i++ {
		body := map[string]any{"name": fmt.Sprintf("Load test fixture %d", i+1), "provider": "jellyfin",
			"url": fakeURL + "/srv/" + sim.key(i), "api_key": fakeKey, "enabled": true}
		if err := api.send("POST", "/api/v1/servers", body, nil); err != nil {
			return fmt.Errorf("add server %d: %w", i+1, err)
		}
	}
	log.Printf("load phase %s: %d servers x %d sessions, %d API clients, %d SSE clients", c.duration, c.servers, c.sessions, c.clients, c.sse)
	ctx, cancel := context.WithTimeout(context.Background(), c.duration)
	defer cancel()
	lat := &latencies{byEP: map[string][]time.Duration{}, errs: map[string]int{}}
	sseDelay := &latencies{byEP: map[string][]time.Duration{}, errs: map[string]int{}}
	var sseEvents, sseDrops atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < c.sse; i++ {
		wg.Go(func() { api.subscribe(ctx, sseDelay, &sseEvents, &sseDrops) })
	}
	if c.churn > 0 {
		wg.Go(func() { sim.churnLoop(ctx, c.churn) })
	}
	loadStart := time.Now()
	for i := 0; i < c.clients; i++ {
		wg.Go(func() { api.hammer(ctx, i, lat, c.think) })
	}
	load := measure(api, pid, c.duration, ctx.Done())
	cancel()
	wg.Wait()
	elapsed := time.Since(loadStart)
	res.Phases = append(res.Phases, summarize("load", load, elapsed))

	var after int64
	_ = api.playCount(&after)
	res.PlaysStarted = after - played
	for ep, ds := range lat.byEP {
		slices.Sort(ds)
		res.Requests += len(ds)
		res.Endpoints = append(res.Endpoints, epResult{Endpoint: ep, Count: len(ds), Errors: lat.errs[ep],
			P50MS: ms(pct(ds, 50)), P95MS: ms(pct(ds, 95)), P99MS: ms(pct(ds, 99)), MaxMS: ms(pct(ds, 100))})
	}
	for ep, n := range lat.errs {
		if _, ok := lat.byEP[ep]; !ok {
			res.Endpoints = append(res.Endpoints, epResult{Endpoint: ep, Errors: n})
		}
	}
	slices.SortFunc(res.Endpoints, func(a, b epResult) int { return strings.Compare(a.Endpoint, b.Endpoint) })
	res.RequestsPerSec = float64(res.Requests) / elapsed.Seconds()
	d := sseDelay.byEP["sessions"]
	slices.Sort(d)
	res.SSEEvents, res.SSEDropped = sseEvents.Load(), sseDrops.Load()
	res.SSEDelayP50MS, res.SSEDelayP95MS, res.SSEDelayMaxMS = ms(pct(d, 50)), ms(pct(d, 95)), ms(pct(d, 100))
	res.DBBytesAfter = dbSize(dataDir)

	report(os.Stdout, res)
	if c.out != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(c.out, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func dbName(p string) string {
	if p == "" {
		return "(empty)"
	}
	return filepath.Base(p)
}

func ms(d time.Duration) float64 { return math.Round(float64(d.Microseconds())/10) / 100 }

func dbSize(dir string) int64 {
	var n int64
	for _, f := range []string{"waywatch.db", "waywatch.db-wal"} {
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil {
			n += st.Size()
		}
	}
	return n
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func waitHealthy(base string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	cl := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		resp, err := cl.Get(base + "/api/v1/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("waywatch did not become healthy")
}

// measure samples the process every second until d passes or done closes.
func measure(api *client, pid int, d time.Duration, done <-chan struct{}) []sample {
	start := time.Now()
	var out []sample
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	end := time.After(d)
	scrape := 0
	for {
		s := sample{At: time.Since(start)}
		if ps, err := procStats(pid); err == nil {
			s.RSS, s.CPU = ps.rss, ps.cpu
		}
		// Go runtime figures come from the /metrics endpoint every 5 s
		// (a scrape is itself work, like a Prometheus server's would be).
		if api != nil && scrape%5 == 0 {
			s.HeapAlloc, s.Goroutines = api.runtimeMetrics()
		}
		scrape++
		out = append(out, s)
		select {
		case <-end:
			return out
		case <-done:
			return out
		case <-tick.C:
		}
	}
}

func summarize(name string, s []sample, d time.Duration) phase {
	p := phase{Name: name, Seconds: d.Seconds()}
	if len(s) < 2 {
		return p
	}
	cpu := s[len(s)-1].CPU - s[0].CPU
	wall := s[len(s)-1].At - s[0].At
	if wall > 0 {
		p.CPUPctOneCore = math.Round(float64(cpu)/float64(wall)*10000) / 100
	}
	var sum float64
	for _, x := range s {
		sum += float64(x.RSS)
		p.RSSMaxMiB = max(p.RSSMaxMiB, float64(x.RSS)/(1<<20))
		p.HeapMaxMiB = max(p.HeapMaxMiB, x.HeapAlloc/(1<<20))
		p.GoroutinesMax = max(p.GoroutinesMax, x.Goroutines)
	}
	p.RSSAvgMiB = sum / float64(len(s)) / (1 << 20)
	p.RSSEndMiB = float64(s[len(s)-1].RSS) / (1 << 20)
	return p
}

func report(w io.Writer, r *results) {
	fmt.Fprintf(w, "\nmachine: %s\nconfig:  %s\nstartup: %.0f ms (process start to healthy)\n\n", r.Machine, r.Config, r.StartupMS)
	fmt.Fprintln(w, "| phase | seconds | CPU (% of one core) | RSS avg MiB | RSS max MiB | RSS at end MiB | Go heap max MiB | goroutines max |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|---:|---:|---:|")
	for _, p := range r.Phases {
		fmt.Fprintf(w, "| %s | %.0f | %.2f | %.1f | %.1f | %.1f | %.1f | %.0f |\n", p.Name, p.Seconds, p.CPUPctOneCore, p.RSSAvgMiB, p.RSSMaxMiB, p.RSSEndMiB, p.HeapMaxMiB, p.GoroutinesMax)
	}
	fmt.Fprintf(w, "\nrequests: %d (%.1f/s), SSE events: %d, SSE disconnects: %d\n", r.Requests, r.RequestsPerSec, r.SSEEvents, r.SSEDropped)
	fmt.Fprintf(w, "sessions events, poll observed -> SSE client: p50 %.1f ms, p95 %.1f ms, max %.1f ms\n", r.SSEDelayP50MS, r.SSEDelayP95MS, r.SSEDelayMaxMS)
	fmt.Fprintf(w, "database: %.1f MiB before, %.1f MiB after; plays recorded during load: %d\n\n",
		float64(r.DBBytesBefore)/(1<<20), float64(r.DBBytesAfter)/(1<<20), r.PlaysStarted)
	fmt.Fprintln(w, "| endpoint | requests | errors | p50 ms | p95 ms | p99 ms | max ms |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|---:|---:|")
	for _, e := range r.Endpoints {
		fmt.Fprintf(w, "| %s | %d | %d | %.1f | %.1f | %.1f | %.1f |\n", e.Endpoint, e.Count, e.Errors, e.P50MS, e.P95MS, e.P99MS, e.MaxMS)
	}
}

// ---------------------------------------------------------------- API client

type client struct {
	base string
	http *http.Client
	csrf string
}

func newClient(base string) (*client, error) {
	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{MaxIdleConnsPerHost: 64, MaxConnsPerHost: 0}
	return &client{base: base, http: &http.Client{Jar: jar, Transport: tr, Timeout: 60 * time.Second}}, nil
}

func (c *client) send(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" && method != "GET" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, b)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func (c *client) setup() error {
	creds := map[string]string{"username": "loadtest", "password": "loadtest-password-1234"}
	if err := c.send("POST", "/api/v1/setup/admin", creds, nil); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if err := c.send("GET", "/api/v1/auth/me", nil, &me); err != nil {
		return err
	}
	c.csrf = me.CSRF
	return nil
}

// playCount reads the number of plays (finished and active) through the API.
func (c *client) playCount(n *int64) error {
	var out struct {
		Total int64 `json:"total"`
	}
	err := c.send("GET", "/api/v1/history?include_active=1&limit=1", nil, &out)
	*n = out.Total
	return err
}

func (c *client) runtimeMetrics() (heap, goroutines float64) {
	req, _ := http.NewRequest("GET", c.base+"/metrics", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, 0
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		v, _ := strconv.ParseFloat(f[1], 64)
		switch f[0] {
		case "go_memstats_alloc_bytes":
			heap = v
		case "go_goroutines":
			goroutines = v
		}
	}
	return heap, goroutines
}

// requestMix is what the dashboard, history and statistics pages request.
func requestMix(now time.Time) []struct{ name, path string } {
	week := now.Add(-7 * 24 * time.Hour).UnixMilli()
	return []struct{ name, path string }{
		{"sessions", "/api/v1/sessions"},
		{"servers", "/api/v1/servers"},
		{"history", "/api/v1/history?limit=50"},
		{"history-page5", "/api/v1/history?limit=50&offset=200"},
		{"history-watched", "/api/v1/history?limit=50&sort=watched_desc"},
		{"stats-summary-30d", "/api/v1/stats/summary"},
		{"stats-timeseries-30d", "/api/v1/stats/timeseries?bucket=day"},
		{"stats-breakdown-user-30d", "/api/v1/stats/breakdown?dimension=user"},
		{"stats-breakdown-method-30d", "/api/v1/stats/breakdown?dimension=method"},
		{"stats-top-movie-30d", "/api/v1/stats/top?kind=movie"},
		{"stats-top-show-30d", "/api/v1/stats/top?kind=show"},
		{"stats-concurrency-7d", fmt.Sprintf("/api/v1/stats/concurrency?bucket=hour&from=%d", week)},
		{"users", "/api/v1/users"},
	}
}

func (c *client) hammer(ctx context.Context, worker int, lat *latencies, think time.Duration) {
	mix := requestMix(time.Now())
	for i := worker; ctx.Err() == nil; i++ {
		r := mix[i%len(mix)]
		req, _ := http.NewRequestWithContext(ctx, "GET", c.base+r.path, nil)
		st := time.Now()
		resp, err := c.http.Do(req)
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if err == nil && resp.StatusCode != 200 {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
		}
		if ctx.Err() != nil {
			return
		}
		lat.add(r.name, time.Since(st), err)
		if think > 0 {
			time.Sleep(think)
		}
	}
}

// subscribe reads the SSE stream and records, for every sessions event,
// the time from the poll that observed it (data.observed_at) to receipt.
func (c *client) subscribe(ctx context.Context, delay *latencies, events, drops *atomic.Int64) {
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, "GET", c.base+"/api/v1/stream", nil)
		cl := &http.Client{Jar: c.http.Jar, Transport: c.http.Transport} // no timeout
		resp, err := cl.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				drops.Add(1)
				time.Sleep(time.Second)
			}
			continue
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		var topic string
		for sc.Scan() {
			line := sc.Text()
			if t, ok := strings.CutPrefix(line, "event: "); ok {
				topic = t
				continue
			}
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			got := time.Now()
			events.Add(1)
			if topic != "sessions" {
				continue
			}
			var ev struct {
				Data struct {
					ObservedAt time.Time `json:"observed_at"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil && !ev.Data.ObservedAt.IsZero() {
				delay.add("sessions", got.Sub(ev.Data.ObservedAt), nil)
			}
		}
		resp.Body.Close()
		if ctx.Err() == nil {
			drops.Add(1)
		}
	}
}

// ---------------------------------------------------------------- simulated sessions

type simulator struct {
	fakeURL   string
	servers   int
	perServer int
	gen       atomic.Int64
}

func (s *simulator) key(i int) string { return fmt.Sprintf("load-%03d", i+1) }

type spec struct {
	ID             string  `json:"id"`
	User           string  `json:"user"`
	Kind           string  `json:"kind"`
	Title          string  `json:"title"`
	Series         string  `json:"series,omitempty"`
	Episode        int     `json:"episode,omitempty"`
	Method         string  `json:"method"`
	PositionPct    float64 `json:"position_pct"`
	RuntimeMinutes int     `json:"runtime_minutes"`
	Device         string  `json:"device"`
	Paused         bool    `json:"paused"`
}

func (s *simulator) sessionsFor(server int, gen int64) []spec {
	methods := []string{"DirectPlay", "DirectPlay", "DirectStream", "Transcode"}
	out := make([]spec, s.perServer)
	for j := range out {
		// One in ten sessions is replaced per generation (churn).
		g := gen
		if j%10 != int(gen%10) {
			g = 0
		}
		sp := spec{ID: fmt.Sprintf("s%d-%d-g%d", server, j, g), User: fmt.Sprintf("loaduser%d", j%max(1, s.perServer*2/3)),
			Kind: "movie", Title: fmt.Sprintf("Synthetic Load Film %d-%d", j, g), Method: methods[j%4],
			PositionPct: float64((j * 7) % 90), RuntimeMinutes: 90 + j%60, Device: fmt.Sprintf("Device %d", j), Paused: j%13 == 5}
		if j%3 == 1 {
			sp.Kind, sp.Series, sp.Episode, sp.Title = "episode", fmt.Sprintf("Synthetic Load Series %d", j%7), 1+j%10, fmt.Sprintf("Episode %d", g)
		}
		out[j] = sp
	}
	return out
}

func (s *simulator) put(server int, gen int64) error {
	b, _ := json.Marshal(s.sessionsFor(server, gen))
	req, _ := http.NewRequest("PUT", s.fakeURL+"/control/"+s.key(server)+"/sessions", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("fake: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *simulator) seed() error {
	for i := 0; i < s.servers; i++ {
		if err := s.put(i, 0); err != nil {
			return err
		}
	}
	return nil
}

func (s *simulator) churnLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g := s.gen.Add(1)
			for i := 0; i < s.servers; i++ {
				_ = s.put(i, g)
			}
		}
	}
}
