package silo

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

func TestCloseReleasesPoolAndPreventsReopening(t *testing.T) {
	f := &fakePG{}
	db := sql.OpenDB(f.connector())
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	p := &Provider{local: &localState{db: db}}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err == nil {
		t.Fatal("retired provider kept pool open")
	}
	if _, err := p.local.get(context.Background(), "test", nil); !errors.Is(err, localdb.ErrUnavailable) {
		t.Fatalf("retired provider reopened: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := (&Provider{}).Close(); err != nil {
		t.Fatal(err)
	}
}
