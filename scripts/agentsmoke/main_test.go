package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAgentProblems(t *testing.T) {
	seen := int64(2000)
	good := agentView{
		Status: "online", OS: "linux", Hostname: "runner", LastSeenAt: &seen,
		Capabilities: []capability{{ID: "cpu", Supported: true}, {ID: "containers", Supported: false, Reason: "cgroup v1"}},
		Latest:       []value{{Metric: "mem.total_bytes", Value: 1}, {Metric: "disk.percent", Label: "/", Value: 40}},
	}
	w := want{since: 1000, os: "linux", hostname: "runner", metrics: []string{"mem.total_bytes", "disk.percent{/}"}, caps: []string{"cpu"}}
	if p := agentProblems(good, w); len(p) != 0 {
		t.Fatalf("passing agent reported problems: %v", p)
	}

	bad := good
	bad.Status = "offline"
	bad.Hostname = "abc123"
	early := int64(500)
	bad.LastSeenAt = &early
	w.metrics = append(w.metrics, "cpu.percent")
	w.caps = append(w.caps, "containers", "network")
	got := strings.Join(agentProblems(bad, w), "\n")
	for _, s := range []string{"status", "no report since", "hostname", "lacks cpu.percent", "containers unsupported: cgroup v1", "network not reported"} {
		if !strings.Contains(got, s) {
			t.Errorf("problems lack %q:\n%s", s, got)
		}
	}

	never := good
	never.LastSeenAt = nil
	if p := agentProblems(never, want{since: 1}); len(p) != 1 {
		t.Errorf("agent that never reported: %v", p)
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList(" a, ,b ,"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("splitList = %q", got)
	}
}

func TestWritePrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "new" {
		t.Fatalf("content %q", b)
	}
	// Windows has no Unix permission bits; only check them elsewhere.
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
}
