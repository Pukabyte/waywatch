//go:build windows

package main

import (
	"context"
	"io"
	"os"

	"golang.org/x/sys/windows/svc"
)

// runService runs under the Windows service manager when started by it
// (see docs/agent.md for sc.exe), otherwise in the foreground.
func runService(args []string) int {
	isService, err := svc.IsWindowsService()
	if err != nil || !isService {
		return runForeground(args)
	}
	h := &service{args: args}
	if err := svc.Run("WaywatchAgent", h); err != nil {
		return exitError
	}
	return h.code
}

type service struct {
	args []string
	code int
}

func (s *service) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	var out io.Writer = io.Discard
	if path := defaultLogFile(s.args); path != "" {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			defer f.Close()
			out = f
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- run(ctx, s.args, out) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case code := <-done:
			cancel()
			s.code = code
			return false, uint32(code)
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				s.code = <-done
				return false, 0
			}
		}
	}
}
