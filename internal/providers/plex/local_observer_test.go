package plex

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type localObservationSink struct {
	samples []providers.OperationObservation
}

func (s *localObservationSink) Observe(v providers.OperationObservation) {
	s.samples = append(s.samples, v)
}

func TestLocalPageObservationIncludesPinnedFailure(t *testing.T) {
	p := localProvider(t, buildPlexDB(t, plexSchema))
	sink := &localObservationSink{}
	p.cfg.Observer = sink
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "2", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(sink.samples) != 1 || !sink.samples[0].Success || sink.samples[0].Source != providers.OperationSourceLocalDB || sink.samples[0].Operation != "library_items" {
		t.Fatalf("local success observation: %+v", sink.samples)
	}
	if !isLocalLibCursor(page.Next) {
		t.Fatal("need source-pinned continuation")
	}
	p.cfg.LocalDB = ""
	if _, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "2", Cursor: page.Next, Limit: 1}); err == nil {
		t.Fatal("missing local DB must fail")
	}
	if len(sink.samples) != 2 || sink.samples[1].Success || sink.samples[1].Source != providers.OperationSourceLocalDB {
		t.Fatalf("pinned failure observation: %+v", sink.samples)
	}
}

func TestLocalFallbackAndAPIHaveSeparateObservations(t *testing.T) {

	f, srv := newFakePlex(t)
	f.json("/library/sections/all", []byte(`{"MediaContainer":{"Directory":[]}}`))
	sink := &localObservationSink{}
	pr, err := New(providers.Config{BaseURL: srv.URL, HTTP: srv.Client(), Credential: providers.Credential{APIKey: testToken}, LocalDB: filepath.Join(t.TempDir(), "missing.db"), Observer: sink})
	if err != nil {
		t.Fatal(err)
	}
	p := pr.(*Provider)
	defer p.Close()
	if _, err := p.Libraries(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.samples) != 2 || sink.samples[0].Source != providers.OperationSourceLocalDB || sink.samples[0].Success || sink.samples[1].Source != providers.OperationSourceAPI || !sink.samples[1].Success {
		t.Fatalf("fallback observations: %+v", sink.samples)
	}
}
