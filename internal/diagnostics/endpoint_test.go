package diagnostics

import (
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fileServer serves a deterministic file of size bytes with range support
// and Cloudflare-style headers.
func fileServer(t *testing.T, size int64, ranges bool) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var sent atomic.Int64
	var hits atomic.Int64 // parallel range requests hit the handler concurrently
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "cloudflare")
		w.Header().Set("CF-Ray", "8c1a2b3c4d5e6f70-AMS")
		w.Header().Set("Set-Cookie", "secret=1")
		if r.URL.Path != "/test.bin" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>home</html>")
			return
		}
		if hits.Add(1) > 2 {
			w.Header().Set("CF-Cache-Status", "HIT")
		} else {
			w.Header().Set("CF-Cache-Status", "MISS")
		}
		from, to := int64(0), size-1
		if rg := r.Header.Get("Range"); ranges && rg != "" {
			parts := strings.SplitN(strings.TrimPrefix(rg, "bytes="), "-", 2)
			from, _ = strconv.ParseInt(parts[0], 10, 64)
			if parts[1] != "" {
				to, _ = strconv.ParseInt(parts[1], 10, 64)
			}
			to = min(to, size-1)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, size))
			w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		buf := make([]byte, 32<<10)
		for n := to - from + 1; n > 0; {
			k := min(int64(len(buf)), n)
			m, err := w.Write(buf[:k])
			sent.Add(int64(m))
			if err != nil {
				return
			}
			n -= int64(m)
		}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, &sent
}

func TestEndpointBlockedWithoutPrivatePermission(t *testing.T) {
	srv, sent := fileServer(t, 1<<20, true)
	r := &Runner{}
	res := r.Run(context.Background(), Target{URL: srv.URL, TestPath: "/test.bin"})
	if res.OK || res.Connect == nil || !res.Connect.Blocked {
		t.Fatalf("loopback should be blocked: %+v %+v", res, res.Connect)
	}
	if sent.Load() != 0 || res.HTTP != nil {
		t.Fatal("data was transferred despite the block")
	}
	if res.ObservedFrom != ObservedFrom || !strings.Contains(res.Note, "not what viewers experience") {
		t.Fatalf("missing observation label: %+v", res)
	}
}

func TestEndpointFullRunIsBounded(t *testing.T) {
	srv, sent := fileServer(t, 64<<20, true)
	r := &Runner{}
	lim := Limits{MaxBytes: 2 << 20, MaxSeconds: 10, Parallel: 4, MaxMbps: 1000}
	res := r.Run(context.Background(), Target{URL: srv.URL, TestPath: "/test.bin", AllowPrivate: true, Limits: lim})
	if !res.OK {
		t.Fatalf("run failed: %+v", res.Errors)
	}
	if res.HTTP.Status != 200 || res.HTTP.CDN == nil || res.HTTP.CDN.Provider != "Cloudflare" || res.HTTP.CDN.POP != "AMS" {
		t.Fatalf("http: %+v %+v", res.HTTP, res.HTTP.CDN)
	}
	if _, leaked := res.HTTP.Headers["set-cookie"]; leaked {
		t.Fatal("cookie header reported")
	}
	if !res.Range.Supported || res.Range.TotalBytes == nil || *res.Range.TotalBytes != 64<<20 {
		t.Fatalf("range: %+v", res.Range)
	}
	if res.Cache.First.CacheStatus != "MISS" || res.Cache.Second.CacheStatus != "HIT" {
		t.Fatalf("cache: %+v %+v", res.Cache.First, res.Cache.Second)
	}
	tp := res.Throughput
	if tp.Single == nil || tp.Single.Bytes != 1<<20 || tp.Single.StoppedBy != "byte_limit" {
		t.Fatalf("single: %+v", tp.Single)
	}
	if tp.Parallel == nil || tp.Parallel.Streams != 4 || tp.Parallel.Bytes != 1<<20 || tp.Parallel.OverlapsSingle {
		t.Fatalf("parallel: %+v", tp.Parallel)
	}
	// Whole run: 2 MiB budget plus at most 256 KiB of probes. The server
	// may have buffered a little more into the socket than was read.
	if res.BytesTotal > lim.MaxBytes+256<<10 {
		t.Fatalf("read %d bytes", res.BytesTotal)
	}
	if sent.Load() > lim.MaxBytes+256<<10+8<<20 {
		t.Fatalf("server sent %d bytes", sent.Load())
	}
}

func TestEndpointBandwidthLimit(t *testing.T) {
	srv, _ := fileServer(t, 64<<20, true)
	r := &Runner{}
	// 2 Mbit/s = 250 KB/s, 2 s per phase.
	res := r.Run(context.Background(), Target{URL: srv.URL, TestPath: "/test.bin", AllowPrivate: true,
		Limits: Limits{MaxBytes: 16 << 20, MaxSeconds: 4, Parallel: 2, MaxMbps: 2}})
	s := res.Throughput.Single
	if s == nil || s.StoppedBy != "time_limit" || !s.CappedByLimit || s.Mbps > 2.6 {
		t.Fatalf("single: %+v", s)
	}
	p := res.Throughput.Parallel
	if p == nil || p.Mbps > 3 || p.MS > 5000 { // generous: CI machines can be slow to set up connections
		t.Fatalf("parallel: %+v", p)
	}
}

func TestEndpointWithoutRangeSupportStaysBounded(t *testing.T) {
	srv, _ := fileServer(t, 200<<20, false)
	r := &Runner{}
	res := r.Run(context.Background(), Target{URL: srv.URL, TestPath: "/test.bin", AllowPrivate: true,
		Limits: Limits{MaxBytes: 1 << 20, MaxSeconds: 10, Parallel: 2, MaxMbps: 1000}})
	if res.Range.Supported {
		t.Fatal("range reported as supported")
	}
	if res.Throughput.Single.Bytes != 512<<10 || res.Throughput.Parallel != nil || !strings.Contains(res.Throughput.Note, "parallel test was skipped") {
		t.Fatalf("throughput: %+v %+v", res.Throughput.Single, res.Throughput)
	}
}

func TestEndpointTLSVerification(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	var requests atomic.Int64
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, "ok")
	})
	// Untrusted certificate: verification fails, nothing is requested, the
	// certificate is reported as read without verification.
	r := &Runner{RootCAs: x509.NewCertPool()}
	res := r.Run(context.Background(), Target{URL: srv.URL, AllowPrivate: true})
	if res.OK || res.TLS == nil || res.TLS.Verified || res.TLS.VerifyError == "" {
		t.Fatalf("tls: %+v", res.TLS)
	}
	if res.TLS.Cert == nil || !res.TLS.Cert.ReadWithoutVerification {
		t.Fatalf("certificate: %+v", res.TLS.Cert)
	}
	if requests.Load() != 0 {
		t.Fatal("a request was sent after verification failed")
	}
	// Trusted: verified handshake with timings.
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	r = &Runner{RootCAs: pool}
	res = r.Run(context.Background(), Target{URL: srv.URL, AllowPrivate: true})
	if !res.OK || !res.TLS.Verified || res.TLS.Version == "" || res.TLS.Cert == nil || res.TLS.Cert.ReadWithoutVerification {
		t.Fatalf("verified tls: %+v %v", res.TLS, res.Errors)
	}
	if res.HTTP.TTFBMS <= 0 || res.Connect.MS < 0 {
		t.Fatalf("timings: %+v %+v", res.HTTP, res.Connect)
	}
}

func TestLimitsAndInputValidation(t *testing.T) {
	for _, l := range []Limits{{MaxBytes: 1 << 40}, {MaxSeconds: 3600}, {Parallel: 64}, {MaxMbps: 100000}, {MaxBytes: 10}} {
		if err := l.Normalize(); err == nil {
			t.Errorf("accepted %+v", l)
		}
	}
	l := Limits{}
	if err := l.Normalize(); err != nil || l != DefaultLimits {
		t.Fatalf("defaults: %+v %v", l, err)
	}
	for _, in := range []EndpointInput{
		{Label: "x", URL: "ftp://example.com"},
		{Label: "x", URL: "https://user:pw@example.com"},
		{Label: "x", URL: "https://example.com", TestPath: "https://other.example/file"},
		{Label: "x", URL: "https://example.com", TestPath: "//other.example/file"},
		{Label: "x", URL: "https://example.com", TestPath: "relative.bin"},
		{Label: "", URL: "https://example.com"},
		{Label: "x", Kind: "satellite", URL: "https://example.com"},
	} {
		if err := in.Validate(); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	ok := EndpointInput{Label: "CDN", Kind: "cdn", URL: "https://media.example.com", TestPath: "/diag/64mb.bin?x=1"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestBucketRate(t *testing.T) {
	b := newBucket(8) // 1 MB/s
	start := time.Now()
	ctx := context.Background()
	for i := 0; i < 16; i++ {
		_ = b.take(ctx, 32<<10) // 512 KiB total
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Fatalf("512 KiB at 1 MB/s took %v", d)
	}
}
