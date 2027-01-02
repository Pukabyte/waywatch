// Package apimonitor manages the configuration bridge for an account-attributed collector.
package apimonitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Enabled    *bool            `json:"enabled"`
	Thresholds map[string]int64 `json:"thresholds"`
	Cooldown   int64            `json:"cooldown_seconds"`
	Quiet      int64            `json:"quiet_seconds"`
}
type ErrorStatus struct {
	Type string  `json:"type"`
	At   float64 `json:"at"`
}
type Status struct {
	ServerID     *int64           `json:"server_id,omitempty"`
	AccountID    *int64           `json:"account_id,omitempty"`
	ServiceID    *int64           `json:"service_id,omitempty"`
	LastSuccess  string           `json:"last_successful_utc,omitempty"`
	ErrorSummary string           `json:"error_summary,omitempty"`
	IncidentID   *int64           `json:"incident_id,omitempty"`
	Checked      string           `json:"checked_utc"`
	Counts       map[string]int64 `json:"counts"`
	Crossed      []string         `json:"crossed"`
	Healthy      bool             `json:"collector_healthy"`
	Coverage     int64            `json:"coverage_seconds"`
	Full         bool             `json:"full_24h_coverage"`
	Error        *ErrorStatus     `json:"error,omitempty"`
	Incident     *int64           `json:"active_incident_id,omitempty"`
	Pending      bool             `json:"pending_delivery"`
}
type Identity struct {
	Username  string `json:"username"`
	ServerID  int64  `json:"server_id"`
	AccountID int64  `json:"account_id"`
	ServiceID int64  `json:"service_id,omitempty"`
}

func (i Identity) Validate() error {
	if strings.TrimSpace(i.Username) == "" || len(i.Username) > 128 || strings.ContainsAny(i.Username, "\r\n\x00") || i.ServerID <= 0 || i.AccountID <= 0 || i.ServiceID < 0 || i.ServerID > 2147483647 || i.AccountID > 2147483647 || i.ServiceID > 2147483647 {
		return errors.New("identity.json needs a username, server_id and account_id")
	}
	return nil
}

type View struct {
	Available bool `json:"available"`
	// Problem says why the bridge files cannot be used; Config is then missing.
	Problem   string  `json:"problem,omitempty"`
	ServiceID int64   `json:"service_id"`
	ServerID  int64   `json:"server_id"`
	AccountID int64   `json:"account_id"`
	Username  string  `json:"username"`
	Config    *Config `json:"config,omitempty"`
	Status    *Status `json:"status,omitempty"`
}

func (c *Config) Validate() error {
	if len(c.Thresholds) != 4 {
		return errors.New("all four thresholds are required")
	}
	for _, k := range []string{"5m", "1h", "24h", "preview_5m"} {
		if c.Thresholds[k] < 1 || c.Thresholds[k] > 1000000000 {
			return errors.New("thresholds must be between 1 and 1000000000")
		}
	}
	if c.Cooldown < 60 || c.Cooldown > 604800 || c.Quiet < 60 || c.Quiet > 86400 {
		return errors.New("cooldown must be 60–604800 seconds; quiet period must be 60–86400 seconds")
	}
	if c.Enabled == nil {
		v := true
		c.Enabled = &v
	}
	return nil
}
func read(dir, name string, out any) error {
	p := filepath.Join(dir, name)
	info, e := os.Lstat(p)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return errors.New("monitor bridge must contain regular files")
	}
	f, e := os.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 65537))
	if name == "config.json" || name == "identity.json" {
		d.DisallowUnknownFields()
	}
	if e = d.Decode(out); e != nil {
		return e
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return errors.New("invalid monitor document")
	}
	return nil
}

// Load reads the bridge. When only the configuration is unusable, the view
// returned with the error still says which account it is for.
func Load(dir string) (View, error) {
	v := View{}
	if dir == "" {
		return v, nil
	}
	var identity Identity
	if e := read(dir, "identity.json", &identity); errors.Is(e, os.ErrNotExist) {
		return v, nil
	} else if e != nil {
		return v, errors.New("identity.json cannot be read or is not valid")
	}
	if e := identity.Validate(); e != nil {
		return v, e
	}
	v.Available = true
	v.Username = identity.Username
	v.ServiceID = identity.ServiceID
	v.ServerID = identity.ServerID
	v.AccountID = identity.AccountID
	var c Config
	if e := read(dir, "config.json", &c); e != nil {
		return v, errors.New("config.json is missing, cannot be read or is not valid")
	}
	if e := c.Validate(); e != nil {
		return v, fmt.Errorf("config.json: %w", e)
	}
	v.Config = &c
	var st Status
	if e := read(dir, "status.json", &st); e == nil {
		if (st.ServerID != nil && *st.ServerID != identity.ServerID) || (st.AccountID != nil && *st.AccountID != identity.AccountID) || (st.ServiceID != nil && *st.ServiceID != identity.ServiceID) {
			v.Status = &Status{ErrorSummary: "Collector status belongs to a different account; waiting for a matching report."}
		} else {
			v.Status = &st
		}
	}
	return v, nil
}
func Save(dir string, c Config) error {
	if dir == "" {
		return errors.New("API request monitor is not configured")
	}
	if e := c.Validate(); e != nil {
		return e
	}
	if v, e := Load(dir); e != nil {
		return e
	} else if !v.Available {
		return errors.New("API request monitor identity is not configured")
	}
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".config-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if _, e = f.Write(append(b, '\n')); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(name, filepath.Join(dir, "config.json"))
}
