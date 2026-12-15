package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agent/collect"
	"github.com/TaakoOfficial/waywatch/internal/agent/probe"
	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Enroll exchanges token for a credential and saves it in cfg's file.
func Enroll(ctx context.Context, cfg *Config, token, version string, log *slog.Logger) error {
	if token == "" {
		return errors.New("an enrollment token is required (--token-file, WAYWATCH_AGENT_TOKEN or --token)")
	}
	cfg.Credential = ""
	c, err := NewClient(cfg, version)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := c.Enroll(ctx, agentproto.EnrollRequest{Token: token, Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version})
	if err != nil {
		return fmt.Errorf("enrollment failed: %w", err)
	}
	cfg.AgentID, cfg.Credential = resp.AgentID, resp.Credential
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("enrolled as agent %d but could not save the configuration: %w", resp.AgentID, err)
	}
	log.Info("enrolled", "agent_id", resp.AgentID, "name", resp.Name, "roles", resp.Roles, "config", cfg.Path())
	return nil
}

// Agent runs the report and probe loops.
type Agent struct {
	cfg       *Config
	version   string
	log       *slog.Logger
	client    *Client
	collector collect.Collector

	interval   time.Duration
	roles      []string // enabled on the server
	samples    []agentproto.Sample
	lastCaps   string
	capsSentAt time.Time

	scheduler *probe.Scheduler
	probeRev  string
	probesAt  time.Time
	// revCh carries revisions seen by the results uploader to the main loop.
	revCh chan string
}

// New prepares an agent from an enrolled configuration.
func New(cfg *Config, version string, log *slog.Logger) (*Agent, error) {
	if cfg.Credential == "" {
		return nil, errors.New("this agent is not enrolled yet: run `waywatch-agent enroll` first")
	}
	c, err := NewClient(cfg, version)
	if err != nil {
		return nil, err
	}
	lim := probe.DefaultLimits()
	lim.AllowLoopback, lim.DenyPrivate = cfg.ProbeAllowLoopback, cfg.ProbeDenyPrivate
	if cfg.ProbeMaxMbps > 0 {
		lim.MaxBPS = cfg.ProbeMaxMbps * 1_000_000
	}
	if cfg.ProbeMaxMB > 0 {
		lim.MaxThroughputBytes = cfg.ProbeMaxMB << 20
	}
	if cfg.ProbeMaxSeconds > 0 {
		lim.MaxThroughputSeconds = cfg.ProbeMaxSeconds
	}
	if cfg.ProbeConcurrency > 0 {
		lim.MaxConcurrent = min(cfg.ProbeConcurrency, 16)
	}
	if cfg.ProbeCAFile != "" {
		pem, err := os.ReadFile(cfg.ProbeCAFile)
		if err != nil {
			return nil, fmt.Errorf("probe CA file: %w", err)
		}
		lim.ExtraCAPEM = string(pem)
	}
	runner, err := probe.NewRunner(lim)
	if err != nil {
		return nil, err
	}
	return &Agent{cfg: cfg, version: version, log: log, client: c,
		collector: collect.New(collect.Options{ProcPath: cfg.ProcPath, SysPath: cfg.SysPath, RootFS: cfg.RootFS, NvidiaSMI: cfg.NvidiaSMI}),
		interval:  agentproto.DefaultIntervalSecond * time.Second, scheduler: probe.NewScheduler(runner), revCh: make(chan string, 1)}, nil
}

func (a *Agent) active(role string) bool {
	return a.cfg.RunsRole(role) && slices.Contains(a.roles, role)
}

func (a *Agent) activeRoles() []string {
	out := []string{}
	for _, r := range []string{agentproto.RoleMetrics, agentproto.RoleProbe} {
		if a.active(r) {
			out = append(out, r)
		}
	}
	return out
}

// Run blocks until ctx ends or the credential is rejected (ErrRevoked).
func (a *Agent) Run(ctx context.Context) error {
	defer a.scheduler.Stop()
	a.log.Info("agent started", "version", a.version, "server", a.client.base.String(), "agent_id", a.cfg.AgentID)
	// Prime counters so the first report after the interval has rates.
	if a.cfg.RunsRole(agentproto.RoleMetrics) {
		a.collector.Collect(ctx)
	}
	errc := make(chan error, 1)
	go func() { errc <- a.resultsLoop(ctx) }()

	wait := time.Duration(0)
	first := true
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-errc:
			return err
		case <-time.After(wait):
		}
		if !first && a.active(agentproto.RoleMetrics) {
			a.samples = append(a.samples, agentproto.Sample{TS: time.Now().UnixMilli(), Values: a.collector.Collect(ctx)})
			if len(a.samples) > agentproto.MaxSamplesPerReport {
				a.samples = a.samples[len(a.samples)-agentproto.MaxSamplesPerReport:]
			}
		}
		first = false
		wait = a.interval
		if err := a.report(ctx); err != nil {
			if errors.Is(err, ErrRevoked) {
				return err
			}
			var re *RetryError
			if errors.As(err, &re) {
				wait = max(wait, re.After)
			}
			if ctx.Err() == nil {
				a.log.Warn("report failed; will retry", "err", err, "buffered_samples", len(a.samples))
			}
			continue
		}
		select {
		case rev := <-a.revCh:
			if rev != a.probeRev {
				a.probesAt = time.Time{}
			}
		default:
		}
		if err := a.syncProbes(ctx); err != nil {
			if errors.Is(err, ErrRevoked) {
				return err
			}
			if ctx.Err() == nil {
				a.log.Warn("could not fetch probe checks", "err", err)
			}
		}
	}
}

func (a *Agent) capabilities() []agentproto.Capability {
	var caps []agentproto.Capability
	if a.cfg.RunsRole(agentproto.RoleMetrics) {
		caps = a.collector.Capabilities()
	}
	if a.active(agentproto.RoleProbe) {
		caps = append(caps, agentproto.Capability{ID: agentproto.CapProbe, Supported: true, Source: "probe runner",
			Reason: "route diagnostics are not available (would need raw ICMP sockets)"})
	}
	return caps
}

func (a *Agent) report(ctx context.Context) error {
	host, _ := os.Hostname()
	rep := agentproto.Report{Version: a.version, Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Roles: a.activeRoles(), Samples: a.samples}
	caps := a.capabilities()
	b, _ := json.Marshal(caps)
	if string(b) != a.lastCaps || time.Since(a.capsSentAt) > 10*time.Minute {
		rep.Capabilities = caps
		if rep.Capabilities == nil {
			rep.Capabilities = []agentproto.Capability{}
		}
	}
	rctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	resp, err := a.client.Report(rctx, rep)
	if err != nil {
		return err
	}
	if rep.Capabilities != nil {
		a.lastCaps, a.capsSentAt = string(b), time.Now()
	}
	a.samples = nil
	wasMetrics := a.active(agentproto.RoleMetrics)
	if !slices.Equal(a.roles, resp.Roles) {
		a.log.Info("roles from server", "roles", resp.Roles, "local_restriction", a.cfg.Roles)
	}
	a.roles = resp.Roles
	if !wasMetrics && a.active(agentproto.RoleMetrics) {
		a.collector.Collect(ctx) // prime after the role was enabled
	}
	if resp.IntervalSeconds >= 10 && resp.IntervalSeconds <= 300 {
		a.interval = time.Duration(resp.IntervalSeconds) * time.Second
	}
	if resp.ProbesRevision != a.probeRev {
		a.probesAt = time.Time{} // refetch
	}
	return nil
}

func (a *Agent) syncProbes(ctx context.Context) error {
	if !a.active(agentproto.RoleProbe) {
		if a.scheduler.Count() > 0 {
			a.scheduler.Update(ctx, nil)
		}
		return nil
	}
	if !a.probesAt.IsZero() && time.Since(a.probesAt) < 5*time.Minute {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	as, err := a.client.Probes(pctx)
	if err != nil {
		return err
	}
	var checks []agentproto.ProbeCheck
	for _, c := range as.Checks {
		if err := agentproto.NormalizeCheck(&c); err != nil {
			a.log.Warn("ignoring probe check the agent does not accept", "check_id", c.ID, "err", err)
			continue
		}
		checks = append(checks, c)
	}
	a.scheduler.Update(ctx, checks)
	a.probeRev, a.probesAt = as.Revision, time.Now()
	a.log.Debug("probe checks updated", "count", len(checks), "revision", as.Revision)
	return nil
}

// resultsLoop uploads probe results as they arrive (batched every few
// seconds) and keeps them buffered while the server is unreachable.
func (a *Agent) resultsLoop(ctx context.Context) error {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	backoff := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.scheduler.Ready():
		case <-tick.C:
		}
		if time.Now().Before(backoff) || a.scheduler.Pending() == 0 {
			continue
		}
		// Let a burst of results accumulate into one request.
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
		for a.scheduler.Pending() > 0 {
			batch := a.scheduler.Take(agentproto.MaxResultsPerPost)
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			resp, err := a.client.Results(rctx, batch)
			cancel()
			if err != nil {
				if errors.Is(err, ErrRevoked) {
					return err
				}
				a.scheduler.Requeue(batch)
				wait := 30 * time.Second
				var re *RetryError
				if errors.As(err, &re) {
					wait = re.After
				}
				backoff = time.Now().Add(wait)
				if ctx.Err() == nil {
					a.log.Warn("could not upload probe results; will retry", "err", err, "pending", a.scheduler.Pending())
				}
				break
			}
			if resp.Rejected > 0 {
				a.log.Debug("server rejected probe results for checks no longer assigned", "rejected", resp.Rejected)
			}
			select {
			case a.revCh <- resp.ProbesRevision:
			default:
			}
		}
	}
}
