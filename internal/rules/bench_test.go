package rules

import (
	"fmt"
	"strconv"
	"testing"
	"time"
)

// BenchmarkEvaluate runs every available condition once (the work of one
// evaluation tick per rule) against a live world of n synthetic sessions
// spread over 50 servers.
func BenchmarkEvaluate(b *testing.B) {
	for _, n := range []int{50, 500} {
		w := benchWorld(n)
		for _, def := range Conditions() {
			if !def.Available {
				continue
			}
			r, err := Normalize(RuleInput{Name: "bench", Condition: def.Kind, Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}})
			if err != nil {
				continue // needs parameters without defaults
			}
			d, _ := Lookup(def.Kind)
			b.Run(fmt.Sprintf("%s/sessions=%d", def.Kind, n), func(b *testing.B) {
				for b.Loop() {
					_ = d.Evaluate(r, w)
				}
			})
		}
	}
}

func benchWorld(n int) *World {
	w := &World{Now: t0.Add(time.Hour), Servers: map[int64]*ServerState{}}
	for i := 1; i <= 50; i++ {
		w.Servers[int64(i)] = &ServerState{ID: int64(i), Name: "Synthetic server " + strconv.Itoa(i), Provider: "jellyfin", Status: "online"}
	}
	methods := []string{"direct_play", "direct_play", "direct_stream", "transcode"}
	for i := 0; i < n; i++ {
		s := sess(int64(1+i%50), "s"+strconv.Itoa(i), "user"+strconv.Itoa(i%(n/3+1)), "Web", "dev"+strconv.Itoa(i), methods[i%4], "playing", -i%120)
		s.Address = "10.0." + strconv.Itoa(i%250) + ".1"
		w.Sessions = append(w.Sessions, s)
		if s.Method == "transcode" {
			w.Transcoded = append(w.Transcoded, s)
		}
	}
	return w
}
