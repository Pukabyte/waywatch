//go:build !windows && !linux

package main

import (
	"errors"
	"time"
)

type procSample struct {
	rss uint64
	cpu time.Duration
}

func procStats(int) (procSample, error) {
	return procSample{}, errors.New("process statistics are only implemented for Linux and Windows")
}
