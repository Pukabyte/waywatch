package agentproto

import (
	"encoding/json"
	"testing"
)

// FuzzNormalizeCheck feeds arbitrary probe checks, as an agent receives
// them from the server, through validation. A check that passes must stay
// within the hard limits, and normalizing it again must not change it.
func FuzzNormalizeCheck(f *testing.F) {
	for _, s := range []string{
		`{"kind":"http","target":"https://media.example.com/health"}`,
		`{"kind":"throughput","target":"https://cdn.example.com/f","config":{"max_bytes":1099511627776}}`,
		`{"kind":"tcp","target":"[::1]:443","interval_seconds":-1,"timeout_ms":99999999}`,
		`{"kind":"dns","target":"example.com"}`, `{"kind":"latency","target":"192.0.2.1"}`,
		`{"kind":"http_range","target":"javascript:alert(1)"}`, `{"kind":"tls","target":"example.com:443"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var c ProbeCheck
		if json.Unmarshal(raw, &c) != nil {
			return
		}
		if err := NormalizeCheck(&c); err != nil {
			return
		}
		if c.IntervalSeconds > ProbeMaxInterval || c.IntervalSeconds <= 0 {
			t.Fatalf("interval %d outside limits", c.IntervalSeconds)
		}
		if c.TimeoutMS > ProbeMaxTimeoutMS || c.TimeoutMS <= 0 {
			t.Fatalf("timeout %d outside limits", c.TimeoutMS)
		}
		if len(c.Target) > 2048 {
			t.Fatalf("target of %d bytes accepted", len(c.Target))
		}
		before, _ := json.Marshal(c)
		again := c
		if err := NormalizeCheck(&again); err != nil {
			t.Fatalf("normalized check fails validation: %v (%s)", err, before)
		}
		if after, _ := json.Marshal(again); string(after) != string(before) {
			t.Fatalf("not idempotent:\n%s\n%s", before, after)
		}
	})
}
