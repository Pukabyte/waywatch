package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type procSample struct {
	rss uint64
	cpu time.Duration
}

// clockTicks is USER_HZ, 100 on every Linux architecture Waywatch targets.
const clockTicks = 100

// procStats returns the resident set size and total CPU time of pid.
func procStats(pid int) (procSample, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procSample{}, err
	}
	// Fields after the parenthesised command name.
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+2:])
	if len(f) < 22 {
		return procSample{}, fmt.Errorf("short /proc stat")
	}
	ut, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	rssPages, _ := strconv.ParseInt(f[21], 10, 64)
	return procSample{rss: uint64(rssPages) * uint64(os.Getpagesize()), cpu: time.Duration(ut+st) * time.Second / clockTicks}, nil
}
