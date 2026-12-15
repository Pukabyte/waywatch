//go:build !windows

package main

func runService(args []string) int { return runForeground(args) }
