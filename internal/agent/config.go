// Package agent is the Waywatch monitoring agent: it enrolls with a central
// Waywatch, then pushes host metrics and runs assigned probe checks over
// outbound HTTPS.
package agent

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Config is the agent configuration. It is stored as JSON (the credential
// included, so the file is written with mode 0600) and can be overridden by
// WAYWATCH_AGENT_* environment variables and flags.
type Config struct {
	Server     string `json:"server"`
	AgentID    int64  `json:"agent_id,omitempty"`
	Credential string `json:"credential,omitempty"`
	// CAFile adds trusted CA certificates (PEM) for the connection to the
	// server, e.g. an internal CA. Verification is never disabled.
	CAFile string `json:"ca_file,omitempty"`
	// AllowHTTP permits an http:// server URL. The credential then travels
	// unencrypted; only use it on a trusted network or loopback.
	AllowHTTP bool `json:"allow_http,omitempty"`
	// Roles restricts what this agent runs; empty = whatever the server
	// enabled for it.
	Roles []string `json:"roles,omitempty"`

	ProcPath  string `json:"proc_path,omitempty"`
	SysPath   string `json:"sys_path,omitempty"`
	RootFS    string `json:"rootfs,omitempty"`
	NvidiaSMI string `json:"nvidia_smi,omitempty"`

	ProbeAllowLoopback bool   `json:"probe_allow_loopback,omitempty"`
	ProbeDenyPrivate   bool   `json:"probe_deny_private,omitempty"`
	ProbeMaxMbps       int64  `json:"probe_max_mbps,omitempty"`
	ProbeMaxMB         int64  `json:"probe_max_mb,omitempty"`
	ProbeMaxSeconds    int    `json:"probe_max_seconds,omitempty"`
	ProbeConcurrency   int    `json:"probe_concurrency,omitempty"`
	ProbeCAFile        string `json:"probe_ca_file,omitempty"`

	LogLevel string `json:"log_level,omitempty"`

	path string
}

// DefaultConfigPath is used when --config and WAYWATCH_AGENT_CONFIG are unset.
func DefaultConfigPath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "waywatch-agent", "agent.json")
	}
	return "waywatch-agent.json"
}

// Path returns where the configuration is stored.
func (c *Config) Path() string { return c.path }

// Options are command-line values that are not stored.
type Options struct {
	Token     string
	TokenFile string
}

// Load reads the config file (if present), then environment variables, then
// flags from args.
func Load(name string, args []string) (*Config, *Options, error) {
	path := env("WAYWATCH_AGENT_CONFIG", "")
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--config="); ok {
			path = v
		} else if (a == "--config" || a == "-config") && i+1 < len(args) {
			path = args[i+1]
		}
	}
	if path == "" {
		path = DefaultConfigPath()
	}
	c := &Config{path: path}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, c); err != nil {
			return nil, nil, fmt.Errorf("config %s: %w", path, err)
		}
		c.path = path
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}

	c.Server = env("WAYWATCH_AGENT_SERVER", c.Server)
	c.CAFile = env("WAYWATCH_AGENT_CA_FILE", c.CAFile)
	c.AllowHTTP = envBool("WAYWATCH_AGENT_ALLOW_HTTP", c.AllowHTTP)
	if v := os.Getenv("WAYWATCH_AGENT_ROLES"); v != "" {
		c.Roles = splitList(v)
	}
	c.ProcPath = env("WAYWATCH_AGENT_PROC_PATH", c.ProcPath)
	c.SysPath = env("WAYWATCH_AGENT_SYS_PATH", c.SysPath)
	c.RootFS = env("WAYWATCH_AGENT_ROOTFS", c.RootFS)
	c.NvidiaSMI = env("WAYWATCH_AGENT_NVIDIA_SMI", c.NvidiaSMI)
	c.ProbeAllowLoopback = envBool("WAYWATCH_AGENT_PROBE_ALLOW_LOOPBACK", c.ProbeAllowLoopback)
	c.ProbeDenyPrivate = envBool("WAYWATCH_AGENT_PROBE_DENY_PRIVATE", c.ProbeDenyPrivate)
	c.ProbeMaxMbps = envInt("WAYWATCH_AGENT_PROBE_MAX_MBPS", c.ProbeMaxMbps)
	c.ProbeMaxMB = envInt("WAYWATCH_AGENT_PROBE_MAX_MB", c.ProbeMaxMB)
	c.ProbeMaxSeconds = int(envInt("WAYWATCH_AGENT_PROBE_MAX_SECONDS", int64(c.ProbeMaxSeconds)))
	c.ProbeConcurrency = int(envInt("WAYWATCH_AGENT_PROBE_CONCURRENCY", int64(c.ProbeConcurrency)))
	c.ProbeCAFile = env("WAYWATCH_AGENT_PROBE_CA_FILE", c.ProbeCAFile)
	c.LogLevel = env("WAYWATCH_AGENT_LOG_LEVEL", c.LogLevel)
	o := &Options{Token: os.Getenv("WAYWATCH_AGENT_TOKEN"), TokenFile: os.Getenv("WAYWATCH_AGENT_TOKEN_FILE")}

	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&c.path, "config", c.path, "configuration file (JSON; holds the credential, written with mode 0600)")
	fs.StringVar(&c.Server, "server", c.Server, "Waywatch base URL, e.g. https://waywatch.example.com")
	fs.StringVar(&o.Token, "token", o.Token, "enrollment token (prefer --token-file or WAYWATCH_AGENT_TOKEN: arguments are visible to other users)")
	fs.StringVar(&o.TokenFile, "token-file", o.TokenFile, "file containing the enrollment token")
	fs.StringVar(&c.CAFile, "ca-file", c.CAFile, "additional trusted CA certificates (PEM) for the server connection")
	fs.BoolVar(&c.AllowHTTP, "allow-http", c.AllowHTTP, "allow an http:// server URL (credential sent unencrypted)")
	roles := strings.Join(c.Roles, ",")
	fs.StringVar(&roles, "roles", roles, "comma-separated roles to run (metrics, probe); empty = as enabled on the server")
	fs.StringVar(&c.ProcPath, "proc-path", c.ProcPath, "procfs location (Linux), e.g. /host/proc in a container")
	fs.StringVar(&c.SysPath, "sys-path", c.SysPath, "sysfs location (Linux), e.g. /host/sys in a container")
	fs.StringVar(&c.RootFS, "rootfs", c.RootFS, "host root file system mount for disk usage, e.g. /host (reads <proc-path>/1/mounts)")
	fs.StringVar(&c.NvidiaSMI, "nvidia-smi", c.NvidiaSMI, "path to nvidia-smi, or \"off\"; empty = look up on PATH")
	fs.BoolVar(&c.ProbeAllowLoopback, "probe-allow-loopback", c.ProbeAllowLoopback, "let probe checks target loopback addresses")
	fs.BoolVar(&c.ProbeDenyPrivate, "probe-deny-private", c.ProbeDenyPrivate, "refuse probe checks to private (RFC 1918, ULA, CGNAT) addresses")
	fs.Int64Var(&c.ProbeMaxMbps, "probe-max-mbps", c.ProbeMaxMbps, "bandwidth cap for throughput and range tests in Mbit/s (default 100)")
	fs.Int64Var(&c.ProbeMaxMB, "probe-max-mb", c.ProbeMaxMB, "byte cap per throughput test in MiB (default and maximum 100)")
	fs.IntVar(&c.ProbeMaxSeconds, "probe-max-seconds", c.ProbeMaxSeconds, "time cap per throughput test (default and maximum 30)")
	fs.IntVar(&c.ProbeConcurrency, "probe-concurrency", c.ProbeConcurrency, "probe checks running at once (default 4)")
	fs.StringVar(&c.ProbeCAFile, "probe-ca-file", c.ProbeCAFile, "additional trusted CA certificates (PEM) for probe targets")
	fs.StringVar(&c.LogLevel, "log-level", c.LogLevel, "debug, info, warn or error")
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	if fs.NArg() > 0 {
		return nil, nil, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	c.Roles = splitList(roles)
	for _, r := range c.Roles {
		if !agentproto.ValidRole(r) {
			return nil, nil, fmt.Errorf("unknown role %q (use metrics and/or probe)", r)
		}
	}
	if o.Token == "" && o.TokenFile != "" {
		b, err := os.ReadFile(o.TokenFile)
		if err != nil {
			return nil, nil, fmt.Errorf("token file: %w", err)
		}
		o.Token = strings.TrimSpace(string(b))
	}
	return c, o, nil
}

// ValidateServer checks the server URL: https (or http with AllowHTTP), no
// credentials, query or fragment.
func (c *Config) ValidateServer() (*url.URL, error) {
	if c.Server == "" {
		return nil, errors.New("server URL is required (--server or WAYWATCH_AGENT_SERVER)")
	}
	u, err := url.Parse(strings.TrimRight(c.Server, "/"))
	if err != nil {
		return nil, fmt.Errorf("server URL: %w", err)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && c.AllowHTTP:
	case u.Scheme == "http":
		return nil, errors.New("server URL uses http://; the credential would be sent unencrypted. Use https://, or pass --allow-http on a trusted network")
	default:
		return nil, errors.New("server URL must start with https://")
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("server URL must be a plain base URL such as https://waywatch.example.com")
	}
	return u, nil
}

// Save writes the configuration with owner-only permissions.
func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// RunsRole reports whether the local configuration allows role.
func (c *Config) RunsRole(role string) bool {
	return len(c.Roles) == 0 || slices.Contains(c.Roles, role)
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envInt(key string, def int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(strings.ToLower(x)); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}
