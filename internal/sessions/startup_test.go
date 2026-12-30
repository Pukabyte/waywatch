package sessions

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

const startupTestKind = providers.KindSilo

var startupProviders sync.Map

func init() {
	providers.Register(providers.Registration{Kind: startupTestKind, New: func(cfg providers.Config) (providers.Provider, error) {
		value, _ := startupProviders.Load(cfg.Credential.APIKey)
		return value.(*startupProvider), nil
	}})
}

type startupProvider struct{ started chan struct{} }

func (*startupProvider) Kind() providers.Kind { return startupTestKind }
func (*startupProvider) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{ID: "synthetic"}, nil
}
func (*startupProvider) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	return providers.Capabilities{providers.CapRealtimeEvents: {Support: providers.SupportNative}}, nil
}
func (*startupProvider) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (p *startupProvider) Stream(ctx context.Context, emit func(providers.Event)) error {
	close(p.started)
	emit(providers.Event{Kind: providers.EventConnected})
	<-ctx.Done()
	return ctx.Err()
}

func TestStartupUsesDetectedRealtimeCapability(t *testing.T) {
	for _, stored := range []providers.Support{providers.SupportUnknown, providers.SupportUnavailable} {
		t.Run(string(stored), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			db, err := database.Open(ctx, filepath.Join(t.TempDir(), "tracker.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			box, _ := security.NewSecretBox(make([]byte, 32))
			store := servers.NewStore(db, box)
			// Persist an older capability result, as on a first connection or key change.
			caps := providers.Capabilities{providers.CapRealtimeEvents: {Support: stored}}
			id, err := store.Create(ctx, servers.Input{Name: "Synthetic", Provider: providers.KindSilo, URL: "http://127.0.0.1:8080", APIKey: t.Name()}, nil, caps)
			if err != nil {
				t.Fatal(err)
			}
			provider := &startupProvider{started: make(chan struct{})}
			startupProviders.Store(t.Name(), provider)
			defer startupProviders.Delete(t.Name())
			tracker := NewTracker(store, NewStore(db), events.NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)), DefaultConfig(), time.Hour, 1)
			if err := tracker.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); tracker.Wait() }()
			select {
			case <-provider.started:
			case <-time.After(5 * time.Second):
				t.Fatal("newly detected realtime support did not start event stream")
			}
			server, err := store.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if !server.Capabilities.Has(providers.CapRealtimeEvents) {
				t.Fatal("detected capability was not persisted")
			}
		})
	}
}
