// Command benchgen writes a SYNTHETIC benchmark database (see
// internal/benchdata and docs/performance.md). The data is made up and
// labelled as such inside the database; it is for performance testing only
// and must never be used as demo or sample data.
//
// Usage:
//
//	go run ./scripts/benchgen -out ./bench-data/waywatch.db -plays 1000000
//
// Point a test instance at the directory with --data-dir to load test the
// API against it (see scripts/loadtest).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

func main() {
	out := flag.String("out", "", "database file to create (must not exist)")
	plays := flag.Int("plays", 100000, "finished plays")
	active := flag.Int("active", 0, "plays left in progress")
	servers := flag.Int("servers", 0, "media servers (0 = default)")
	users := flag.Int("users", 0, "media users per server (0 = default)")
	days := flag.Int("days", 0, "days of history (0 = default)")
	events := flag.Float64("events", 0, "average timeline events per play (0 = default)")
	seed := flag.Uint64("seed", 1, "random seed")
	flag.Parse()
	if *out == "" {
		log.Fatal("-out is required")
	}
	if _, err := os.Stat(*out); err == nil {
		log.Fatalf("%s exists; refusing to overwrite", *out)
	}
	ctx := context.Background()
	db, err := database.Open(ctx, *out)
	if err != nil {
		log.Fatal(err)
	}
	spec := benchdata.Spec{Plays: *plays, ActivePlays: *active, Servers: *servers, UsersPerServer: *users, Days: *days,
		EventsPerPlay: *events, Seed: *seed}
	start := time.Now()
	res, err := benchdata.Generate(ctx, db, spec)
	if err != nil {
		db.Close()
		log.Fatal(err)
	}
	if err := db.Close(); err != nil {
		log.Fatal(err)
	}
	st, _ := os.Stat(*out)
	fmt.Printf("synthetic dataset written to %s in %s\n", *out, time.Since(start).Round(time.Millisecond))
	fmt.Printf("servers=%d users=%d devices=%d plays=%d events=%d checks=%d size=%.1f MiB\n",
		len(res.ServerIDs), res.Users, res.Devices, res.Plays, res.Events, res.Checks, float64(st.Size())/(1<<20))
}
