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

var cleanupRegistration sync.Once
var cleanupFactories sync.Map

type cleanupProvider struct {
	userListProvider
	closed chan struct{}
}

func (p *cleanupProvider) Close() error { close(p.closed); return nil }

func TestTrackerClosesProviderOnReloadAndShutdown(t *testing.T) {
	cleanupRegistration.Do(func() {
		providers.Register(providers.Registration{Kind: providers.KindJellyfin, New: func(cfg providers.Config) (providers.Provider, error) {
			p := &cleanupProvider{closed: make(chan struct{})}
			value, _ := cleanupFactories.Load(cfg.Credential.APIKey)
			value.(chan *cleanupProvider) <- p
			return p, nil
		}})
	})
	made := make(chan *cleanupProvider, 4)
	cleanupFactories.Store(t.Name(), made)
	defer cleanupFactories.Delete(t.Name())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "cleanup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := security.NewSecretBox(make([]byte, 32))
	store := servers.NewStore(db, box)
	id, err := store.Create(ctx, servers.Input{Name: "test", Provider: providers.KindJellyfin, URL: "http://127.0.0.1:8096", APIKey: t.Name()}, nil, providers.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	tracker := NewTracker(store, NewStore(db), events.NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)), DefaultConfig(), time.Hour, 1)
	if err := tracker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); tracker.Wait() }()
	receive := func() *cleanupProvider {
		t.Helper()
		select {
		case p := <-made:
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("provider was not created")
			return nil
		}
	}
	closed := func(p *cleanupProvider) {
		t.Helper()
		select {
		case <-p.closed:
		case <-time.After(5 * time.Second):
			t.Fatal("retired provider was not closed")
		}
	}
	first := receive()
	tracker.Reload(id)
	second := receive()
	closed(first)
	cancel()
	tracker.Wait()
	closed(second)
}
