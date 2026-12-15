package probe

import (
	"bytes"
	"context"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

func runner(t *testing.T, mod func(*Limits)) *Runner {
	t.Helper()
	lim := DefaultLimits()
	lim.AllowLoopback = true // test servers listen on 127.0.0.1
	if mod != nil {
		mod(&lim)
	}
	r, err := NewRunner(lim)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

var blob = bytes.Repeat([]byte("waywatch"), 512<<10) // 4 MiB

func fileServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte("status: healthy"))
		case "/file":
			http.ServeContent(w, r, "file.bin", time.Unix(0, 0), bytes.NewReader(blob))
		case "/norange":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(blob[:1<<20])
		default:
			http.NotFound(w, r)
		}
	}))
}

func check(kind, target string, cfg agentproto.ProbeConfig) agentproto.ProbeCheck {
	c := agentproto.ProbeCheck{ID: 1, Kind: kind, Target: target, Config: cfg}
	if kind == agentproto.ProbeThroughput {
		c.IntervalSeconds = agentproto.ProbeThroughputMinInterval
	}
	return c
}

func TestHTTPCheck(t *testing.T) {
	srv := fileServer()
	defer srv.Close()
	r := runner(t, nil)
	res := r.Run(context.Background(), check(agentproto.ProbeHTTP, srv.URL+"/health", agentproto.ProbeConfig{ExpectContains: "healthy"}))
	if !res.OK || res.Detail.StatusCode != 200 || res.LatencyMS == nil {
		t.Fatalf("%+v", res)
	}
	res = r.Run(context.Background(), check(agentproto.ProbeHTTP, srv.URL+"/missing", agentproto.ProbeConfig{}))
	if res.OK || res.Detail.StatusCode != 404 || !strings.Contains(res.Error, "404") {
		t.Fatalf("%+v", res)
	}
	res = r.Run(context.Background(), check(agentproto.ProbeHTTP, srv.URL+"/missing", agentproto.ProbeConfig{ExpectStatus: []int{404}}))
	if !res.OK {
		t.Fatalf("expected status list ignored: %+v", res)
	}
}

func TestDestinationPolicy(t *testing.T) {
	srv := fileServer()
	defer srv.Close()
	strict := runner(t, func(l *Limits) { l.AllowLoopback = false })
	res := strict.Run(context.Background(), check(agentproto.ProbeHTTP, srv.URL+"/health", agentproto.ProbeConfig{}))
	if res.OK || !strings.Contains(res.Error, "not allowed") {
		t.Fatalf("loopback reached without permission: %+v", res)
	}
	// Cloud metadata (link-local) is refused even with every option open.
	open := runner(t, nil)
	res = open.Run(context.Background(), check(agentproto.ProbeTCP, "169.254.169.254:80", agentproto.ProbeConfig{}))
	if res.OK || !strings.Contains(res.Error, "not allowed") {
		t.Fatalf("link-local reached: %+v", res)
	}
	if err := open.CheckAddress(netip.MustParseAddr("192.168.1.10")); err != nil {
		t.Fatalf("private refused by default: %v", err)
	}
	deny := runner(t, func(l *Limits) { l.DenyPrivate = true })
	if err := deny.CheckAddress(netip.MustParseAddr("192.168.1.10")); err == nil {
		t.Fatal("private allowed with DenyPrivate")
	}
}

func TestRangeCheck(t *testing.T) {
	srv := fileServer()
	defer srv.Close()
	r := runner(t, nil)
	res := r.Run(context.Background(), check(agentproto.ProbeHTTPRange, srv.URL+"/file", agentproto.ProbeConfig{RangeBytes: 65536}))
	if !res.OK || res.Detail.StatusCode != 206 || res.Detail.Bytes == nil || *res.Detail.Bytes != 65536 || res.Detail.ContentRange != "bytes 0-65535/4194304" {
		t.Fatalf("%+v %v", res, res.Detail.Bytes)
	}
	res = r.Run(context.Background(), check(agentproto.ProbeHTTPRange, srv.URL+"/norange", agentproto.ProbeConfig{RangeBytes: 65536}))
	if res.OK || !strings.Contains(res.Error, "206") {
		t.Fatalf("server without range support passed: %+v", res)
	}
}

func TestThroughputCaps(t *testing.T) {
	srv := fileServer()
	defer srv.Close()
	r := runner(t, nil)
	// Byte cap: stops at 1 MiB of the 4 MiB file.
	res := r.Run(context.Background(), check(agentproto.ProbeThroughput, srv.URL+"/file",
		agentproto.ProbeConfig{MaxBytes: 1 << 20, MaxSeconds: 10, MaxBPS: 1_000_000_000}))
	if !res.OK || res.Detail.Bytes == nil || *res.Detail.Bytes != 1<<20 || res.Detail.StoppedBy != "bytes" || res.Detail.ThroughputBPS == nil {
		t.Fatalf("%+v", res)
	}
	// Bandwidth cap: 1 MiB at 8 Mbit/s (1 MB/s) takes about a second.
	start := time.Now()
	res = r.Run(context.Background(), check(agentproto.ProbeThroughput, srv.URL+"/file",
		agentproto.ProbeConfig{MaxBytes: 1 << 20, MaxSeconds: 10, MaxBPS: 8_000_000}))
	if el := time.Since(start); el < 900*time.Millisecond {
		t.Fatalf("bandwidth cap not applied: %v", el)
	}
	if !res.OK || res.Detail.ThroughputBPS == nil {
		t.Fatalf("%+v", res)
	}
	if bps := *res.Detail.ThroughputBPS; bps > 8_000_000*1.1 {
		t.Fatalf("measured %v bit/s above the 8 Mbit/s cap", bps)
	}
	// Time cap: the agent-wide limit (1 s) wins over the check's 10 s.
	short := runner(t, func(l *Limits) { l.MaxThroughputSeconds = 1; l.MaxBPS = 8_000_000 })
	res = short.Run(context.Background(), check(agentproto.ProbeThroughput, srv.URL+"/file",
		agentproto.ProbeConfig{MaxBytes: 4 << 20, MaxSeconds: 10, MaxBPS: 1_000_000_000}))
	if !res.OK || res.Detail.Bytes == nil || res.Detail.Seconds == nil {
		t.Fatalf("time cap: %+v", res)
	}
	if res.Detail.StoppedBy != "time" || *res.Detail.Bytes >= 4<<20 || *res.Detail.Seconds > 2 {
		t.Fatalf("time cap: %+v bytes=%d", res, *res.Detail.Bytes)
	}
}

func TestTCPLatencyAndDNS(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	r := runner(t, nil)
	res := r.Run(context.Background(), check(agentproto.ProbeTCP, ln.Addr().String(), agentproto.ProbeConfig{}))
	if !res.OK || res.LatencyMS == nil {
		t.Fatalf("tcp %+v", res)
	}
	res = r.Run(context.Background(), check(agentproto.ProbeLatency, ln.Addr().String(), agentproto.ProbeConfig{Count: 3}))
	if !res.OK || res.Detail.Sent != 3 || res.Detail.Lost != 0 || res.Detail.MinMS == nil || res.Detail.JitterMS == nil {
		t.Fatalf("latency %+v", res)
	}
	// A closed port fails every attempt.
	addr := ln.Addr().String()
	ln.Close()
	res = r.Run(context.Background(), check(agentproto.ProbeLatency, addr, agentproto.ProbeConfig{Count: 2}))
	if res.OK || res.Detail.Lost != 2 {
		t.Fatalf("closed port %+v", res)
	}
	res = r.Run(context.Background(), check(agentproto.ProbeDNS, "localhost", agentproto.ProbeConfig{}))
	if !res.OK || len(res.Detail.Addresses) == 0 {
		t.Fatalf("dns %+v", res)
	}
}

func TestTLSCheck(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	// The test certificate is not in the system roots: reported, not trusted.
	res := runner(t, nil).Run(context.Background(), check(agentproto.ProbeTLS, host, agentproto.ProbeConfig{MinDays: 1}))
	if res.OK || res.Detail.CertVerified == nil || *res.Detail.CertVerified || res.Detail.CertNotAfter == 0 || !strings.Contains(res.Error, "not trusted") {
		t.Fatalf("%+v", res)
	}
	// Trusting the test CA makes it pass.
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	trusted := runner(t, func(l *Limits) { l.ExtraCAPEM = string(caPEM) })
	res = trusted.Run(context.Background(), check(agentproto.ProbeTLS, host, agentproto.ProbeConfig{MinDays: 1, ServerName: "example.com"}))
	if !res.OK || !*res.Detail.CertVerified || res.Detail.TLSVersion == "" || *res.Detail.CertDaysLeft < 1 {
		t.Fatalf("%+v", res)
	}
	// Requiring more days than the certificate has left fails.
	res = trusted.Run(context.Background(), check(agentproto.ProbeTLS, host, agentproto.ProbeConfig{MinDays: 365, ServerName: "example.com"}))
	if res.OK && *res.Detail.CertDaysLeft < 365 {
		t.Fatalf("min days ignored: %+v", res)
	}
}

func TestAgentRejectsUnboundedAssignment(t *testing.T) {
	r := runner(t, nil)
	res := r.Run(context.Background(), agentproto.ProbeCheck{ID: 9, Kind: agentproto.ProbeThroughput, Target: "https://x.example/f",
		IntervalSeconds: 900, Config: agentproto.ProbeConfig{MaxBytes: 10 << 30}})
	if res.OK || !strings.Contains(res.Error, "rejected by agent") {
		t.Fatalf("%+v", res)
	}
}

func TestSchedulerRunsAndBuffers(t *testing.T) {
	srv := fileServer()
	defer srv.Close()
	s := NewScheduler(runner(t, nil))
	s.firstDelay = func(time.Duration) time.Duration { return 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Update(ctx, []agentproto.ProbeCheck{{ID: 5, Kind: agentproto.ProbeHTTP, Target: srv.URL + "/health", IntervalSeconds: 30}})
	select {
	case <-s.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("no result")
	}
	got := s.Take(10)
	if len(got) != 1 || got[0].CheckID != 5 || !got[0].OK {
		t.Fatalf("%+v", got)
	}
	s.Requeue(got)
	if s.Pending() != 1 {
		t.Fatal("requeue lost a result")
	}
	s.Update(ctx, nil)
	if s.Count() != 0 {
		t.Fatal("check not removed")
	}
	s.Stop()
}
