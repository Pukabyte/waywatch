// Command waywatch-agent is the optional Waywatch monitoring agent. It
// reports host metrics and/or runs remote probe checks, always connecting
// out to the central Waywatch over HTTPS.
//
//	waywatch-agent enroll --server https://waywatch.example.com --token-file token.txt
//	waywatch-agent run
//	waywatch-agent check      # print what this host can report, no network
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agent"
	"github.com/TaakoOfficial/waywatch/internal/agent/collect"
)

var flagHelp = flag.ErrHelp

// Set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Exit codes. 3 tells service managers not to restart a revoked agent.
const (
	exitError   = 1
	exitUsage   = 2
	exitRevoked = 3
)

const usage = `waywatch-agent: Waywatch monitoring agent

Usage:
  waywatch-agent enroll --server URL (--token-file FILE | --token TOKEN) [--config FILE]
  waywatch-agent run [--config FILE] [options]
  waywatch-agent check [options]     print capabilities and one sample; no network
  waywatch-agent version

Every option can also be set as a WAYWATCH_AGENT_* environment variable, and all
but --config and the enrollment token in the config file; run
"waywatch-agent run --help" for the list. See docs/agent.md.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(exitUsage)
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println("waywatch-agent", version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	case "enroll":
		os.Exit(enroll(args))
	case "run":
		os.Exit(runService(args))
	case "check":
		os.Exit(check(args))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(exitUsage)
	}
}

func newLogger(level string, w io.Writer) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn", "warning":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

func enroll(args []string) int {
	cfg, opts, err := agent.Load("waywatch-agent enroll", args)
	if err != nil {
		if errors.Is(err, flagHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, err)
		return exitUsage
	}
	log := newLogger(cfg.LogLevel, os.Stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := agent.Enroll(ctx, cfg, opts.Token, version, log); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	fmt.Println("Enrolled. Credential saved to", cfg.Path())
	fmt.Println("Start the agent with: waywatch-agent run --config", cfg.Path())
	return 0
}

// run loads the configuration, enrolls first when a token is supplied and
// the agent has no credential yet (container deployments), then runs until
// ctx ends.
func run(ctx context.Context, args []string, logOut io.Writer) int {
	cfg, opts, err := agent.Load("waywatch-agent run", args)
	if err != nil {
		if errors.Is(err, flagHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, err)
		return exitUsage
	}
	log := newLogger(cfg.LogLevel, logOut)
	if cfg.Credential == "" && opts.Token != "" {
		if err := agent.Enroll(ctx, cfg, opts.Token, version, log); err != nil {
			log.Error("enrollment failed", "err", err)
			return exitError
		}
	}
	a, err := agent.New(cfg, version, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return exitError
	}
	err = a.Run(ctx)
	switch {
	case errors.Is(err, agent.ErrRevoked):
		log.Error("stopping", "err", err)
		return exitRevoked
	case err != nil:
		log.Error("stopped", "err", err)
		return exitError
	}
	log.Info("stopped")
	return 0
}

func runForeground(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, args, os.Stderr)
}

func check(args []string) int {
	cfg, _, err := agent.Load("waywatch-agent check", args)
	if err != nil {
		if errors.Is(err, flagHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, err)
		return exitUsage
	}
	c := collect.New(collect.Options{ProcPath: cfg.ProcPath, SysPath: cfg.SysPath, RootFS: cfg.RootFS, NvidiaSMI: cfg.NvidiaSMI})
	ctx := context.Background()
	c.Collect(ctx)
	time.Sleep(2 * time.Second)
	vals := c.Collect(ctx)
	fmt.Println("Capabilities:")
	for _, cp := range c.Capabilities() {
		mark := "no "
		if cp.Supported {
			mark = "yes"
		}
		line := fmt.Sprintf("  %-20s %s  %s", cp.ID, mark, cp.Source)
		if cp.Reason != "" {
			line += "\n      " + cp.Reason
		}
		fmt.Println(line)
	}
	sort.Slice(vals, func(i, j int) bool {
		if vals[i].Metric != vals[j].Metric {
			return vals[i].Metric < vals[j].Metric
		}
		return vals[i].Label < vals[j].Label
	})
	fmt.Println("\nSample (two readings 2 s apart):")
	for _, v := range vals {
		label := ""
		if v.Label != "" {
			label = "{" + v.Label + "}"
		}
		fmt.Printf("  %s%s = %.6g\n", v.Metric, label, v.Value)
	}
	return 0
}

// defaultLogFile is used by the Windows service, which has no console.
func defaultLogFile(args []string) string {
	cfg, _, err := agent.Load("waywatch-agent run", args)
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(cfg.Path()), "agent.log")
}
