// Package agentproto defines the wire contract between the Waywatch
// monitoring agent (cmd/waywatch-agent) and the central server. It depends
// only on the standard library so the agent binary stays small.
//
// The agent always initiates the connection (push model):
//
//	POST /api/v1/agent/enroll          exchange a single-use enrollment token for a credential
//	POST /api/v1/agent/report          heartbeat, capabilities and metric samples
//	GET  /api/v1/agent/probes          probe checks assigned to this agent
//	POST /api/v1/agent/probe-results   results of those checks
//
// Every call except enroll sends "Authorization: Bearer wwa_...".
package agentproto

import "regexp"

// Credential and token prefixes. They differ from user API tokens ("wwt_"),
// so an agent credential is never accepted as a user token and vice versa,
// and secret scanners can recognise them.
const (
	CredentialPrefix  = "wwa_"
	EnrollTokenPrefix = "wwe_"
)

// Roles an agent can run.
const (
	RoleMetrics = "metrics"
	RoleProbe   = "probe"
)

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { return r == RoleMetrics || r == RoleProbe }

// Request size limits enforced by the server (and respected by the agent).
const (
	MaxEnrollBytes        = 8 << 10
	MaxReportBytes        = 512 << 10
	MaxProbeResultsBytes  = 256 << 10
	MaxSamplesPerReport   = 60
	MaxValuesPerSample    = 600
	MaxCapabilities       = 64
	MaxResultsPerPost     = 200
	MaxLabelLen           = 96
	MaxErrorLen           = 300
	MaxCapabilityTextLen  = 300
	DefaultIntervalSecond = 30
)

// EnrollRequest is sent once with the enrollment token.
type EnrollRequest struct {
	Token    string `json:"token"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
}

// EnrollResponse carries the long-lived credential. It is returned only once;
// the server stores a hash.
type EnrollResponse struct {
	AgentID         int64    `json:"agent_id"`
	Name            string   `json:"name"`
	Credential      string   `json:"credential"`
	Roles           []string `json:"roles"`
	IntervalSeconds int      `json:"interval_seconds"`
}

// Capability describes one metric family on this host: whether the agent can
// collect it and, if not, why. Reason is shown to administrators.
type Capability struct {
	ID        string `json:"id"`
	Supported bool   `json:"supported"`
	Source    string `json:"source,omitempty"` // e.g. "/proc/stat", "nvidia-smi -q -x"
	Reason    string `json:"reason,omitempty"` // why unsupported, or a limitation note
}

// Value is one measurement. Label distinguishes instances (mount point,
// interface, disk, GPU, sensor, container); empty for host-wide values.
type Value struct {
	Metric string  `json:"m"`
	Label  string  `json:"l,omitempty"`
	Value  float64 `json:"v"`
}

// Sample is every value collected at one instant (Unix ms).
type Sample struct {
	TS     int64   `json:"ts"`
	Values []Value `json:"values"`
}

// Report is the periodic heartbeat. Samples is empty for probe-only agents.
// Capabilities may be omitted when unchanged since the last accepted report.
type Report struct {
	Version      string       `json:"version"`
	Hostname     string       `json:"hostname"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	Roles        []string     `json:"roles"`
	Capabilities []Capability `json:"capabilities,omitempty"`
	Samples      []Sample     `json:"samples,omitempty"`
}

// ReportResponse tells the agent how often to report and whether its probe
// assignments changed.
type ReportResponse struct {
	IntervalSeconds int      `json:"interval_seconds"`
	Roles           []string `json:"roles"`
	ProbesRevision  string   `json:"probes_revision"`
	Accepted        int      `json:"accepted"`
}

// Probe kinds.
const (
	ProbeHTTP       = "http"
	ProbeDNS        = "dns"
	ProbeTCP        = "tcp"
	ProbeLatency    = "latency"
	ProbeTLS        = "tls"
	ProbeHTTPRange  = "http_range"
	ProbeThroughput = "throughput"
)

// ProbeKinds lists the implemented kinds.
var ProbeKinds = []string{ProbeHTTP, ProbeDNS, ProbeTCP, ProbeLatency, ProbeTLS, ProbeHTTPRange, ProbeThroughput}

// Hard limits for probe configuration. The server rejects checks beyond them
// and the agent clamps to its own (possibly lower) local limits.
const (
	ProbeMinInterval            = 30
	ProbeMaxInterval            = 86400
	ProbeThroughputMinInterval  = 900
	ProbeRangeMinInterval       = 60
	ProbeMaxTimeoutMS           = 30000
	ProbeMaxBodyBytes           = 64 << 10   // http: body read and discarded, never returned
	ProbeMaxRangeBytes          = 8 << 20    // http_range
	ProbeMaxThroughputBytes     = 100 << 20  // throughput
	ProbeMaxThroughputSeconds   = 30         // throughput
	ProbeMaxBandwidthBPS        = 1000000000 // 1 Gbit/s
	ProbeDefaultBandwidthBPS    = 100000000  // 100 Mbit/s
	ProbeDefaultThroughputBytes = 25 << 20
	ProbeDefaultThroughputSecs  = 15
	ProbeDefaultRangeBytes      = 1 << 20
	ProbeMaxLatencyCount        = 10
)

// ProbeConfig holds the kind-specific options. Unused fields are zero.
type ProbeConfig struct {
	// http
	Method         string `json:"method,omitempty"`          // GET or HEAD
	ExpectStatus   []int  `json:"expect_status,omitempty"`   // empty: 200-399
	ExpectContains string `json:"expect_contains,omitempty"` // optional substring in the first 64 KiB
	// dns
	RecordType string `json:"record_type,omitempty"` // A, AAAA or ANY
	Resolver   string `json:"resolver,omitempty"`    // optional host:port; default system resolver
	Expect     string `json:"expect,omitempty"`      // optional address that must be in the answer
	// latency
	Count int `json:"count,omitempty"`
	// tls
	ServerName string `json:"server_name,omitempty"`
	MinDays    int    `json:"min_days,omitempty"`
	// http_range
	RangeBytes int64 `json:"range_bytes,omitempty"`
	// throughput
	MaxBytes   int64 `json:"max_bytes,omitempty"`
	MaxSeconds int   `json:"max_seconds,omitempty"`
	MaxBPS     int64 `json:"max_bps,omitempty"` // bits per second
}

// ProbeCheck is one assignment. Target is a URL (http, http_range,
// throughput), a host name (dns) or host:port (tcp, latency, tls).
type ProbeCheck struct {
	ID              int64       `json:"id"`
	Kind            string      `json:"kind"`
	Target          string      `json:"target"`
	IntervalSeconds int         `json:"interval_seconds"`
	TimeoutMS       int         `json:"timeout_ms"`
	Config          ProbeConfig `json:"config"`
}

// ProbeAssignments is the reply to GET /api/v1/agent/probes.
type ProbeAssignments struct {
	Revision string       `json:"revision"`
	Checks   []ProbeCheck `json:"checks"`
}

// ProbeDetail carries measured facts. Absent fields were not measured.
type ProbeDetail struct {
	StatusCode    int      `json:"status_code,omitempty"`
	TTFBMS        *float64 `json:"ttfb_ms,omitempty"`
	Bytes         *int64   `json:"bytes,omitempty"`
	ThroughputBPS *float64 `json:"throughput_bps,omitempty"` // bits per second
	Seconds       *float64 `json:"seconds,omitempty"`
	StoppedBy     string   `json:"stopped_by,omitempty"` // throughput: bytes, time or eof
	ContentRange  string   `json:"content_range,omitempty"`
	Addresses     []string `json:"addresses,omitempty"`
	RemoteAddr    string   `json:"remote_addr,omitempty"`
	MinMS         *float64 `json:"min_ms,omitempty"`
	MaxMS         *float64 `json:"max_ms,omitempty"`
	JitterMS      *float64 `json:"jitter_ms,omitempty"`
	Sent          int      `json:"sent,omitempty"`
	Lost          int      `json:"lost,omitempty"`
	TLSVersion    string   `json:"tls_version,omitempty"`
	CertSubject   string   `json:"cert_subject,omitempty"`
	CertIssuer    string   `json:"cert_issuer,omitempty"`
	CertNotAfter  int64    `json:"cert_not_after,omitempty"` // Unix ms
	CertDaysLeft  *float64 `json:"cert_days_left,omitempty"`
	CertVerified  *bool    `json:"cert_verified,omitempty"`
	CertDNSNames  []string `json:"cert_dns_names,omitempty"`
}

// ProbeResult is one execution of a check.
type ProbeResult struct {
	CheckID   int64       `json:"check_id"`
	TS        int64       `json:"ts"`
	OK        bool        `json:"ok"`
	LatencyMS *float64    `json:"latency_ms,omitempty"`
	Error     string      `json:"error,omitempty"`
	Detail    ProbeDetail `json:"detail"`
}

// ProbeResults is the body of POST /api/v1/agent/probe-results.
type ProbeResults struct {
	Results []ProbeResult `json:"results"`
}

// ProbeResultsResponse acknowledges stored results.
type ProbeResultsResponse struct {
	Accepted       int    `json:"accepted"`
	Rejected       int    `json:"rejected"`
	ProbesRevision string `json:"probes_revision"`
}

var metricName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$`)

// ValidMetricName reports whether name has the dotted lower-case form the
// server accepts (e.g. "cpu.percent").
func ValidMetricName(name string) bool { return len(name) <= 64 && metricName.MatchString(name) }
