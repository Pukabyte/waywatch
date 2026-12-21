package sessions

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestPushSessionsKeepsOnlyTheNewestList(t *testing.T) {
	w := &worker{push: make(chan []providers.Session, 1)}
	w.pushSessions([]providers.Session{{ID: "old"}})
	w.pushSessions([]providers.Session{{ID: "new"}})

	got := <-w.push
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("got %+v, want only the newest list", got)
	}
	select {
	case extra := <-w.push:
		t.Fatalf("unexpected second list %+v", extra)
	default:
	}
}

func TestPushSessionsEmptyListIsNotNil(t *testing.T) {
	w := &worker{push: make(chan []providers.Session, 1)}
	w.pushSessions(nil)
	if got := <-w.push; got == nil {
		t.Fatal("an empty pushed list must stay non-nil so liveFromMachine treats it as reachable")
	}
}
