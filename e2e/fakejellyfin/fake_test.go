package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/jellyfin"
)

// TestAdapterUnderstandsFixture runs the real Jellyfin adapter against the
// fixture, so the e2e suite fails here first if the two drift apart.
func TestAdapterUnderstandsFixture(t *testing.T) {
	ts := httptest.NewServer(New(DefaultAPIKey))
	defer ts.Close()
	base := ts.URL + "/srv/adapter-check"
	ctx := context.Background()

	info, ok, err := jellyfin.Identify(ctx, ts.Client(), base)
	if err != nil || !ok {
		t.Fatalf("Identify = %v, %v", ok, err)
	}
	if info.Name != "adapter-check" || info.Version != Version {
		t.Fatalf("Identify info = %+v", info)
	}
	det, err := providers.Detect(ctx, ts.Client(), base)
	if err != nil || det.Kind != providers.KindJellyfin {
		t.Fatalf("Detect = %+v, %v", det, err)
	}

	p, err := jellyfin.New(providers.Config{BaseURL: base, HTTP: ts.Client(), Credential: providers.Credential{APIKey: DefaultAPIKey}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Info(ctx); err != nil {
		t.Fatalf("Info: %v", err)
	}
	caps, err := p.DetectCapabilities(ctx)
	if err != nil {
		t.Fatalf("DetectCapabilities: %v", err)
	}
	if !caps.Has(providers.CapSessions) || caps.Has(providers.CapRealtimeEvents) {
		t.Fatalf("capabilities = %+v", caps)
	}

	put(t, ts.URL+"/control/adapter-check/sessions", []SessionSpec{
		{ID: "a", Title: "Fixture Movie", PositionPct: 50},
		{ID: "b", User: "carol", Kind: "episode", Title: "Pilot", Series: "Fixture Show", Method: "Transcode", Paused: true},
	})
	sessions, err := p.Sessions(ctx)
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	movie, ep := sessions[0], sessions[1]
	if movie.Item.Title != "Fixture Movie" || movie.Item.Type != providers.ItemMovie || movie.Method != providers.MethodDirectPlay ||
		movie.State != providers.StatePlaying || movie.PositionMS < 3_600_000 || movie.UserName != "alice" {
		t.Fatalf("movie session = %+v", movie)
	}
	if ep.Item.SeriesTitle != "Fixture Show" || ep.Item.Type != providers.ItemEpisode || ep.Method != providers.MethodTranscode ||
		ep.State != providers.StatePaused || ep.Transcode == nil || ep.Source.HDR != "HDR10" {
		t.Fatalf("episode session = %+v", ep)
	}

	users, err := p.(providers.UserLister).Users(ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("Users = %+v, %v", users, err)
	}
	um := p.(providers.UserManager)
	var bob providers.User
	for _, u := range users {
		if u.Name == "bob" {
			bob = u
		}
	}
	if err := um.SetUserDisabled(ctx, bob.ID, true); err != nil {
		t.Fatalf("disable bob: %v", err)
	}
	if users, _ = p.(providers.UserLister).Users(ctx); !users[1].IsDisabled {
		t.Fatalf("bob not disabled: %+v", users[1])
	}
	if err := um.SetUserDisabled(ctx, users[0].ID, true); providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("disabling the administrator: %v", err)
	}
	if err := um.SetUserDisabled(ctx, bob.ID, false); err != nil {
		t.Fatalf("enable bob: %v", err)
	}
	libs, err := p.(providers.LibraryLister).Libraries(ctx)
	if err != nil || len(libs) != 2 || libs[0].ItemCount == nil || *libs[0].ItemCount != 42 {
		t.Fatalf("Libraries = %+v, %v", libs, err)
	}
	img, ct, err := p.(providers.ImageFetcher).Image(ctx, movie.Item.ImageItemID, "primary", 200)
	if err != nil || ct != "image/png" {
		t.Fatalf("Image = %q, %v", ct, err)
	}
	_ = img.Close()

	if err := p.(providers.SessionController).StopPlayback(ctx, movie.ID); err != nil {
		t.Fatalf("StopPlayback: %v", err)
	}
	if sessions, _ = p.Sessions(ctx); len(sessions) != 1 {
		t.Fatalf("after stop: %d sessions", len(sessions))
	}

	bad, _ := jellyfin.New(providers.Config{BaseURL: base, HTTP: ts.Client(), Credential: providers.Credential{APIKey: "wrong"}})
	if _, err := bad.Info(ctx); providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("wrong key: %v", err)
	}
}

func put(t *testing.T, url string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(b))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("PUT %s: %d %s", url, resp.StatusCode, body)
	}
}
