package metrics

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func observe(o providers.Observer, operation string, source providers.OperationSource, ok bool) {
	o.Observe(providers.OperationObservation{Operation: operation, Source: source, Success: ok, Duration: 12 * time.Millisecond})
}

func TestProviderRecorderBoundsAndConcurrentObservations(t *testing.T) {
	r := newProviderRecorder()
	o := r.ForServer(1, providers.KindPlex)
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() { observe(o, "raw-secret-path?token=never-export", providers.OperationSourceAPI, true) })
	}
	wg.Wait()
	// Invalid source is dropped instead of being relabelled as API.
	observe(o, "sessions", providers.OperationSource("unknown"), true)
	s := r.snapshot()
	if len(s) != 1 || s[0].key.operation != "other" || s[0].count != 100 || s[0].key.source != providers.OperationSourceAPI {
		t.Fatalf("snapshot=%+v", s)
	}
}

func TestProviderRecorderReplacementAndDeleteDeactivateOldObservers(t *testing.T) {
	r := newProviderRecorder()
	old := r.ForServer(1, providers.KindPlex)
	observe(old, "library_items", providers.OperationSourceAPI, true)
	replaced := r.ForServer(1, providers.KindEmby)
	observe(old, "library_items", providers.OperationSourceAPI, true)
	observe(replaced, "library_items", providers.OperationSourceLocalDB, false)
	s := r.snapshot()
	if len(s) != 1 || s[0].provider != providers.KindEmby || s[0].count != 1 {
		t.Fatalf("replacement snapshot=%+v", s)
	}
	r.RemoveServer(1)
	observe(replaced, "library_items", providers.OperationSourceLocalDB, true)
	if got := r.snapshot(); len(got) != 0 {
		t.Fatalf("deleted server retained metrics=%+v", got)
	}
}

func TestProviderMetricExpositionRedactsUntrustedOperation(t *testing.T) {
	c, db, _ := setup(t)
	ctx := context.Background()
	now := database.NowMS()
	mustExec(t, db, `INSERT INTO servers(id,name,provider,url,credential_enc,status,created_at,updated_at) VALUES(9,'Media','plex','http://server',x'00','online',?,?)`, now, now)
	o := c.providers.ForServer(9, providers.KindPlex)
	observe(o, "/library/metadata/secret-title?X-Plex-Token=never-export", providers.OperationSourceAPI, true)
	var b strings.Builder
	if err := c.Write(ctx, &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "secret-title") || strings.Contains(out, "never-export") {
		t.Fatalf("secret leaked in metrics: %s", out)
	}
	if !strings.Contains(out, `waywatch_provider_operations_total{server_id="9",server_name="Media",provider="plex",operation="other",source="api",outcome="success"} 1`) {
		t.Fatalf("missing operation counter: %s", out)
	}
	if !strings.Contains(out, "waywatch_provider_operation_duration_seconds_bucket") {
		t.Fatalf("missing duration histogram: %s", out)
	}
}
