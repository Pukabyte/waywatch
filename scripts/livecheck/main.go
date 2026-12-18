// Command livecheck exercises Waywatch's media server adapters against a real
// server and prints a pass/fail report. It is a developer tool for verifying
// the adapters; docs/research/live-verification.md records what it found.
//
// Subcommands:
//
//	check     read paths: identity, capabilities, users, devices, libraries,
//	          recently added, artwork, scheduled tasks, sessions, the realtime
//	          event stream, server-side history import, a wrong API key and an
//	          unreachable server.
//	scenario  everything in check, plus scripted playback. livecheck signs in
//	          as an ordinary (non-administrator) user of a TEST server, acts as
//	          an API client (session reports, direct and transcoded streams,
//	          its own WebSocket) and asserts what the adapter reports while it
//	          plays: state, play method, codecs, resolution, pauses, transcode
//	          decisions, and delivery of the stop and message commands.
//	manage    disables and re-enables an ordinary account of a TEST server
//	          through the adapter and checks on the server that it cannot
//	          sign in while disabled and that the rest of its policy is
//	          unchanged.
//	setup     prepares a fresh TEST server through its documented API: startup
//	          wizard, an administrator and an ordinary user, an API key and a
//	          library pointing at a folder of test clips.
//
// Secrets are never taken from arguments and never printed. The API key is
// read from the environment variable named by -key-env (default
// WAYWATCH_LIVECHECK_KEY) or from -key-file; user passwords come from
// -password-env / -admin-password-env.
//
// scenario and setup change server state (sessions, users, libraries). Run
// them only against a disposable test server.
//
// Examples:
//
//	WAYWATCH_LIVECHECK_KEY=... go run ./scripts/livecheck check -provider jellyfin -url http://127.0.0.1:8196
//	go run ./scripts/livecheck scenario -provider emby -url http://127.0.0.1:8296 -key-file key.txt -user viewer
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/all"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "check":
		err = runCheck(args, false)
	case "scenario":
		err = runCheck(args, true)
	case "setup":
		err = runSetup(args)
	case "manage":
		err = runManage(args)
	case "-h", "-help", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: livecheck check|scenario|manage|setup -provider jellyfin|emby|... -url URL [flags]")
	fmt.Fprintln(os.Stderr, "run 'livecheck <subcommand> -h' for the flags of a subcommand")
}

// common holds the flags every subcommand shares.
type common struct {
	provider string
	url      string
	keyEnv   string
	keyFile  string
	timeout  time.Duration
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.provider, "provider", "", "adapter kind: jellyfin, emby, ...")
	fs.StringVar(&c.url, "url", "", "server base URL, for example http://127.0.0.1:8096")
	fs.StringVar(&c.keyEnv, "key-env", "WAYWATCH_LIVECHECK_KEY", "environment variable holding the API key")
	fs.StringVar(&c.keyFile, "key-file", "", "file holding the API key (overrides -key-env)")
	fs.DurationVar(&c.timeout, "timeout", 5*time.Minute, "overall time limit")
}

func (c *common) validate() error {
	if !providers.Kind(c.provider).Valid() && !registered(c.provider) {
		return fmt.Errorf("-provider %q is not a registered adapter", c.provider)
	}
	if c.url == "" {
		return errors.New("-url is required")
	}
	c.url = strings.TrimRight(c.url, "/")
	return nil
}

func registered(kind string) bool {
	for _, r := range providers.Registered() {
		if string(r.Kind) == kind {
			return true
		}
	}
	return false
}

// apiKey reads the credential from -key-file or the -key-env variable.
func (c *common) apiKey() (string, error) {
	if c.keyFile != "" {
		b, err := os.ReadFile(c.keyFile)
		if err != nil {
			return "", fmt.Errorf("read -key-file: %w", err)
		}
		k := strings.TrimSpace(string(b))
		if k == "" {
			return "", errors.New("-key-file is empty")
		}
		return k, nil
	}
	k := strings.TrimSpace(os.Getenv(c.keyEnv))
	if k == "" {
		return "", fmt.Errorf("no API key: set %s or pass -key-file", c.keyEnv)
	}
	return k, nil
}

// secretEnv reads a password from the named environment variable.
func secretEnv(name, what string) (string, error) {
	v := os.Getenv(name)
	if v == "" {
		return "", fmt.Errorf("no %s: set the environment variable %s", what, name)
	}
	return v, nil
}

// ---------------------------------------------------------------- report

// Status is the outcome of one check.
type Status string

const (
	Pass Status = "PASS"
	Fail Status = "FAIL"
	Skip Status = "SKIP" // not applicable or not testable here; Detail says why
	Info Status = "INFO" // informational output, never a failure
)

// Result is one line of the report.
type Result struct {
	Name    string        `json:"name"`
	Status  Status        `json:"status"`
	Detail  string        `json:"detail,omitempty"`
	Elapsed time.Duration `json:"elapsed_ns"`
	Data    any           `json:"data,omitempty"`
}

// Report collects results and scrubs secrets from everything it prints.
type Report struct {
	Provider string    `json:"provider"`
	URL      string    `json:"url"`
	Started  time.Time `json:"started"`
	Results  []Result  `json:"results"`

	secrets []string
	out     io.Writer
	verbose bool
}

func (r *Report) scrub(s string) string {
	for _, sec := range r.secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return s
}

// Add records a result and prints it immediately.
func (r *Report) Add(res Result) {
	res.Detail = r.scrub(res.Detail)
	if res.Data != nil {
		// Round-trip through JSON so the stored data is scrubbed too.
		if b, err := json.Marshal(res.Data); err == nil {
			var v any
			if json.Unmarshal([]byte(r.scrub(string(b))), &v) == nil {
				res.Data = v
			}
		}
	}
	r.Results = append(r.Results, res)
	if r.out == nil {
		return
	}
	fmt.Fprintf(r.out, "%-4s  %-28s %7s  %s\n", res.Status, res.Name, res.Elapsed.Round(time.Millisecond), res.Detail)
	if r.verbose && res.Data != nil {
		b, _ := json.MarshalIndent(res.Data, "      ", "  ")
		fmt.Fprintf(r.out, "      %s\n", b)
	}
}

// Run times fn and records its result. fn returns the status, a one-line
// detail and optional structured data.
func (r *Report) Run(name string, fn func() (Status, string, any)) Status {
	start := time.Now()
	st, detail, data := fn()
	r.Add(Result{Name: name, Status: st, Detail: detail, Elapsed: time.Since(start), Data: data})
	return st
}

// Failed counts FAIL results.
func (r *Report) Failed() int {
	n := 0
	for _, res := range r.Results {
		if res.Status == Fail {
			n++
		}
	}
	return n
}

func (r *Report) summary() {
	if r.out == nil {
		return
	}
	counts := map[Status]int{}
	for _, res := range r.Results {
		counts[res.Status]++
	}
	fmt.Fprintf(r.out, "\n%d passed, %d failed, %d skipped, %d informational\n", counts[Pass], counts[Fail], counts[Skip], counts[Info])
}

// errText formats an adapter error with its classification and hint.
func errText(err error) string {
	var pe *providers.Error
	if errors.As(err, &pe) {
		s := pe.Error()
		if pe.Hint != "" {
			s += " — " + pe.Hint
		}
		return s
	}
	return err.Error()
}

func withTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, d)
}
