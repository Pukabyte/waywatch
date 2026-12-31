package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func TestBackupVerifyRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "waywatch.db")
	db, err := database.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	db.W.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('marker','"before"',0)`)
	m := New(db, filepath.Join(dir, "backups"))
	info, err := m.Create(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if !ValidName(info.Name) {
		t.Fatalf("bad name %s", info.Name)
	}
	db.W.Exec(`UPDATE settings SET value='"after"' WHERE key='marker'`)
	db.Close()

	keep, err := Restore(ctx, filepath.Join(dir, "backups", info.Name), dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if keep == "" {
		t.Fatal("previous database not kept")
	}
	db, err = database.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	db.R.QueryRow(`SELECT value FROM settings WHERE key='marker'`).Scan(&v)
	if v != `"before"` {
		t.Fatalf("restored value %s", v)
	}
}

func TestRestoreRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.db")
	os.WriteFile(bad, []byte("not a database"), 0o600)
	if _, err := Restore(context.Background(), bad, filepath.Join(dir, "w.db"), ""); err == nil {
		t.Fatal("garbage restored")
	}
}

func TestValidNameBlocksTraversal(t *testing.T) {
	for _, n := range []string{"../secret.key", "waywatch-20261201-000000-manual.db/../x", "x.db", "waywatch.db"} {
		if ValidName(n) {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestPruneKeepsNewestAuto(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{dir: dir, Keep: 2}
	for _, n := range []string{"waywatch-20261201-000000-auto.db", "waywatch-20261202-000000-auto.db", "waywatch-20261203-000000-auto.db", "waywatch-20261101-000000-manual.db"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	m.prune()
	list, _ := m.List()
	if len(list) != 3 {
		t.Fatalf("left %v", list)
	}
	for _, b := range list {
		if b.Name == "waywatch-20261201-000000-auto.db" {
			t.Fatal("oldest auto backup kept")
		}
	}
}
