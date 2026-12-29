package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckWritable(t *testing.T) {
	dir := t.TempDir()
	if err := checkWritable(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left %d files behind", len(left))
	}
	if err := checkWritable(filepath.Join(dir, "missing")); err == nil || !strings.Contains(err.Error(), "chown") {
		t.Errorf("got %v, want the command that fixes it", err)
	}
}
