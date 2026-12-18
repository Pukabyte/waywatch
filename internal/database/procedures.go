package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// A procedure is a migration step written in Go. A migration file names one
// with a line "-- waywatch:procedure <name>"; the file's SQL is then not
// executed (it documents the step).
type procedure func(ctx context.Context, tx *sql.Tx) error

var procedures = map[string]procedure{
	"servers_allow_plex": serversAllowPlex,
}

var procedureLine = regexp.MustCompile(`(?m)^--\s*waywatch:procedure\s+([a-z0-9_]+)\s*$`)

func procedureOf(m migration) (procedure, bool, error) {
	mm := procedureLine.FindStringSubmatch(m.sql)
	if mm == nil {
		return nil, false, nil
	}
	p, ok := procedures[mm[1]]
	if !ok {
		return nil, false, fmt.Errorf("migration %s: unknown procedure %q", m.name, mm[1])
	}
	return p, true, nil
}

func foreignKeyCheck(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table string
		var rowid sql.NullInt64
		var parent string
		var fkid int64
		_ = rows.Scan(&table, &rowid, &parent, &fkid)
		return fmt.Errorf("foreign key violation in %s (row %d) referencing %s", table, rowid.Int64, parent)
	}
	return rows.Err()
}

var providerCheck = regexp.MustCompile(`(?i)CHECK\s*\(\s*provider\s+IN\s*\(([^)]*)\)\s*\)`)
var createServers = regexp.MustCompile(`(?i)^\s*CREATE\s+TABLE\s+("servers"|servers)\b`)

// serversAllowPlex rebuilds servers so its provider CHECK admits 'plex',
// following steps 4-10 of SQLite's generalized ALTER TABLE procedure (the
// caller handles steps 1-3, 11 and 12: foreign keys off, the transaction,
// commit and foreign keys on).
func serversAllowPlex(ctx context.Context, tx *sql.Tx) error {
	var def string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema WHERE type='table' AND name='servers'`).Scan(&def); err != nil {
		return fmt.Errorf("read servers definition: %w", err)
	}
	m := providerCheck.FindStringSubmatchIndex(def)
	if m == nil {
		return errors.New("servers.provider CHECK constraint not found")
	}
	list := def[m[2]:m[3]]
	if strings.Contains(list, "'plex'") {
		return nil // already allowed
	}
	newDef := def[:m[3]] + ",'plex'" + def[m[3]:]
	if !createServers.MatchString(newDef) {
		return errors.New("unexpected servers definition")
	}
	newDef = createServers.ReplaceAllString(newDef, "CREATE TABLE servers_new")

	// Step 3: remember the table's indexes and triggers, and views that
	// mention it.
	type obj struct{ typ, name, sql string }
	var objs []obj
	rows, err := tx.QueryContext(ctx, `SELECT type,name,sql FROM sqlite_schema
		WHERE sql IS NOT NULL AND ((tbl_name='servers' AND type IN ('index','trigger')) OR (type='view' AND sql LIKE '%servers%'))`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var o obj
		if err := rows.Scan(&o.typ, &o.name, &o.sql); err != nil {
			rows.Close()
			return err
		}
		objs = append(objs, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var before int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers`).Scan(&before); err != nil {
		return err
	}
	for _, o := range objs {
		if o.typ == "view" {
			if _, err := tx.ExecContext(ctx, `DROP VIEW "`+strings.ReplaceAll(o.name, `"`, `""`)+`"`); err != nil {
				return err
			}
		}
	}
	// Steps 4-7: create, copy, drop, rename.
	for _, stmt := range []string{newDef, `INSERT INTO servers_new SELECT * FROM servers`, `DROP TABLE servers`, `ALTER TABLE servers_new RENAME TO servers`} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(stmt)[0], err)
		}
	}
	// Step 8: recreate indexes, triggers and views.
	for _, o := range objs {
		if _, err := tx.ExecContext(ctx, o.sql); err != nil {
			return fmt.Errorf("recreate %s %s: %w", o.typ, o.name, err)
		}
	}
	var after int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers`).Scan(&after); err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("servers rebuild copied %d of %d rows", after, before)
	}
	return nil
}
