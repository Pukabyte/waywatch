package database

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// A foreign key without an index makes every delete of the referenced row
// read the whole table that refers to it, and counting a device's plays read
// every play.
func TestReferencesToLargeTablesAreIndexed(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for q, index := range map[string]string{
		`SELECT COUNT(*) FROM plays WHERE device_id=? AND state='ended'`: "COVERING INDEX plays_device ",
		`SELECT id FROM plays WHERE device_id=?`:                         "INDEX plays_device ",
		`SELECT id FROM library_item_events WHERE item_id=?`:             "INDEX library_item_events_item ",
	} {
		var a, b, c int
		var plan string
		if err := db.R.QueryRow(`EXPLAIN QUERY PLAN `+q, 1).Scan(&a, &b, &c, &plan); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(plan, "SEARCH") || !strings.Contains(plan, index) {
			t.Errorf("%s: %s", q, plan)
		}
	}
}
