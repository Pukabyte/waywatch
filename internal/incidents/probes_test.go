package incidents

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

func TestProbeResultsOpenRegionalIncidents(t *testing.T) {
	h := newHarness(t)
	sid := h.server
	result := func(kind string, ok bool, server *int64) events.Event {
		return events.Event{Topic: events.TopicProbeResult, Data: infra.ProbeResultEvent{
			CheckID: 7, CheckName: "home https", Kind: kind, ServerID: server,
			AgentID: 3, AgentName: "fra-1", Location: "eu-central", TS: h.now.UnixMilli(), OK: ok, Error: "connect timeout",
		}}
	}

	// Quality checks and checks not linked to a server never open incidents.
	h.s.handle(h.ctx, result("throughput", false, &sid))
	h.s.handle(h.ctx, result("tls", false, &sid))
	h.s.handle(h.ctx, result("http", false, nil))
	h.advance(5 * time.Minute)
	if n := len(h.list(StatusOpen)); n != 0 {
		t.Fatalf("quality or unlinked probe opened %d incidents", n)
	}

	// A failing reachability check opens a regional incident after the delay.
	h.s.handle(h.ctx, result("http", false, &sid))
	h.advance(3 * time.Minute)
	open := h.list(StatusOpen)
	if len(open) != 1 || open[0].Region != "eu-central" || !strings.Contains(open[0].Title, "eu-central") {
		t.Fatalf("regional incident: %+v", open)
	}
	// Waywatch's own polls being fine does not resolve it; the probe recovering does.
	h.status(sid, "online", "")
	if n := len(h.list(StatusOpen)); n != 1 {
		t.Fatal("regional incident resolved by another source")
	}
	e := result("http", true, &sid)
	r := e.Data.(infra.ProbeResultEvent)
	r.TS = h.now.UnixMilli()
	e.Data = r
	h.s.handle(h.ctx, e)
	if n := len(h.list(StatusOpen)); n != 0 {
		t.Fatal("regional incident not resolved by the probe recovering")
	}
}
