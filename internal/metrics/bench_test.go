package metrics

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// BenchmarkWrite renders /metrics against a synthetic dataset
// (internal/benchdata, WAYWATCH_BENCH_PLAYS plays, default 100 000).
// "cold" re-reads the database values every time (a scrape after the 30 s
// cache expired); "cached" is a scrape within the cache lifetime.
func BenchmarkWrite(b *testing.B) {
	db, _ := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), false)
	box, _ := security.NewSecretBox(make([]byte, 32))
	c := New(Options{DB: db, Servers: servers.NewStore(db, box), Version: "bench", StartedAt: time.Now()})
	ctx := context.Background()
	b.Run("cold", func(b *testing.B) {
		for b.Loop() {
			c.mu.Lock()
			c.cached = nil
			c.mu.Unlock()
			if err := c.Write(ctx, io.Discard); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached", func(b *testing.B) {
		for b.Loop() {
			if err := c.Write(ctx, io.Discard); err != nil {
				b.Fatal(err)
			}
		}
	})
}
