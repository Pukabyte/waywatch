package apimonitor

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConfigRoundtripAndValidation(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`{"username":"sample-account","server_id":7,"account_id":82,"service_id":301}`), 0644)
	c := Config{Thresholds: map[string]int64{"5m": 1000, "1h": 5000, "24h": 5000, "preview_5m": 25}, Cooldown: 21600, Quiet: 600}
	if e := c.Validate(); e != nil {
		t.Fatal(e)
	}
	if !*c.Enabled {
		t.Fatal("legacy default disabled")
	}
	b := []byte(`{"thresholds":{"5m":1000,"1h":5000,"24h":5000,"preview_5m":25},"cooldown_seconds":21600,"quiet_seconds":600}`)
	os.WriteFile(filepath.Join(d, "config.json"), b, 0600)
	v, e := Load(d)
	if e != nil || !v.Available || v.AccountID != 82 {
		t.Fatal(e)
	}
	disabled := false
	c.Enabled = &disabled
	c.Thresholds["5m"] = 123
	if e = Save(d, c); e != nil {
		t.Fatal(e)
	}
	v, e = Load(d)
	if e != nil || *v.Config.Enabled || v.Config.Thresholds["5m"] != 123 {
		t.Fatal("save did not persist")
	}
	info, _ := os.Stat(filepath.Join(d, "config.json"))
	// Windows has no permission bits; Go reports 0666 for every writable file.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("insecure mode")
	}
	c.Thresholds["5m"] = 0
	if Save(d, c) == nil {
		t.Fatal("invalid threshold accepted")
	}
	v, _ = Load(d)
	if v.Config.Thresholds["5m"] != 123 {
		t.Fatal("invalid input changed disk")
	}
}
func TestUnavailableAndUnsafeFiles(t *testing.T) {
	v, e := Load("")
	if e != nil || v.Available {
		t.Fatal("optional unavailable")
	}
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`{"username":"sample-account","server_id":7,"account_id":82}`), 0644)
	other := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(other, []byte(`{}`), 0600)
	os.Symlink(other, filepath.Join(d, "config.json"))
	if _, e = Load(d); e == nil {
		t.Fatal("symlink accepted")
	}
	os.Remove(filepath.Join(d, "config.json"))
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`{"service_id":999}`), 0600)
	if _, e = Load(d); e == nil {
		t.Fatal("identity injection accepted")
	}
}

func TestIdentityMissingInvalidAndDynamic(t *testing.T) {
	d := t.TempDir()
	v, e := Load(d)
	if e != nil || v.Available || v.Username != "" {
		t.Fatal("missing identity must be unavailable", e)
	}
	for _, doc := range []string{`{"username":"sample","server_id":0,"account_id":82}`, `{"username":"","server_id":7,"account_id":82}`, `{"username":"sample","server_id":7,"account_id":82,"service_id":-1}`, `{"username":"sample","server_id":7,"account_id":82,"other":1}`} {
		os.WriteFile(filepath.Join(d, "identity.json"), []byte(doc), 0644)
		if _, e := Load(d); e == nil {
			t.Fatal("invalid identity accepted")
		}
	}
	if e := (Identity{Username: "Other account", ServerID: 12, AccountID: 105}).Validate(); e != nil {
		t.Fatal(e)
	}
}

func TestStatusIdentityMismatchDoesNotAttributeCounts(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`{"username":"sample-account","server_id":7,"account_id":82}`), 0644)
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`{"thresholds":{"5m":1000,"1h":5000,"24h":5000,"preview_5m":25},"cooldown_seconds":21600,"quiet_seconds":600}`), 0600)
	os.WriteFile(filepath.Join(d, "status.json"), []byte(`{"account_id":83,"collector_healthy":true,"counts":{"5m":456},"incident_id":14}`), 0644)
	v, e := Load(d)
	if e != nil || v.Status == nil || v.Status.Healthy || v.Status.Counts != nil || v.Status.IncidentID != nil || v.Status.ErrorSummary == "" {
		t.Fatal("mismatched collector status attributed to current identity", v, e)
	}
	os.WriteFile(filepath.Join(d, "status.json"), []byte(`{"account_id":82,"collector_healthy":true,"counts":{"5m":456}}`), 0644)
	v, e = Load(d)
	if e != nil || !v.Status.Healthy || v.Status.Counts["5m"] != 456 {
		t.Fatal("matching status rejected", e)
	}
}
