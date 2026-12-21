package localdb

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIsPostgres(t *testing.T) {
	for s, want := range map[string]bool{
		"postgres://u:p@h/db": true, "postgresql://h/db": true, " POSTGRES://h/db": true,
		"/media/library.db": false, "C:\\x.db": false, "": false, "postgresx://h/db": false,
	} {
		if IsPostgres(s) != want {
			t.Errorf("%q", s)
		}
	}
}

func TestPGConfigForcesReadOnly(t *testing.T) {
	cfg, err := pgConfig("postgres://u:s3cret@127.0.0.1:5432/silo?default_transaction_read_only=off&statement_timeout=0")
	if err != nil {
		t.Fatal(err)
	}
	rp := cfg.RuntimeParams
	if rp["default_transaction_read_only"] != "on" || rp["statement_timeout"] != "30000" || rp["application_name"] != "waywatch" {
		t.Fatalf("%v", rp)
	}
	if cfg.ConnectTimeout != 5*time.Second {
		t.Fatal(cfg.ConnectTimeout)
	}
}

func TestPGConfigRejectsInvalid(t *testing.T) {
	for _, s := range []string{"/x.db", "postgres://", "postgres://host", "postgres://host/", "postgres://u:p@/db", "postgres://u:p@h:notaport/db"} {
		_, err := pgConfig(s)
		if err == nil || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q: %v", s, err)
		}
		if err != nil && strings.Contains(err.Error(), "p@") {
			t.Errorf("leak: %v", err)
		}
	}
}

func TestScrubAndOpenErrorNoSecret(t *testing.T) {
	dsn := "postgres://u:s3cret!@127.0.0.1:1/silo"
	if m := scrub("dial failed for "+dsn+" password s3cret!", dsn); strings.Contains(m, "s3cret") {
		t.Fatal(m)
	}
	_, err := OpenPostgres(dsn)
	if err == nil || !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("%v", err)
	}
}

func TestRedactPostgres(t *testing.T) {
	if got := RedactPostgres("postgres://u:pw@h:5432/db?sslmode=disable"); got != "postgres://u@h:5432/db" {
		t.Fatal(got)
	}
	if RedactPostgres("not a url") != "" {
		t.Fatal("expected empty")
	}
}
