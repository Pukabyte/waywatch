// Package itemtags stores the genres and actors of library items: each name
// once in library_names, and a row of integers per item and name in
// library_item_names.
//
// Before migration 0029 every item had its own copy of each name, in
// library_item_tags. Convert moves those rows in the background, so until it
// has finished an item's names may still be there. They are always all in one
// of the two tables, and queries read both (see Has and Pending).
package itemtags

import (
	"context"
	"database/sql"
	"fmt"
)

// Kinds of names, as stored in library_names.kind and library_item_names.kind.
const (
	Actor = 0
	Genre = 1
)

// oldKind is the kind column of library_item_tags.
func oldKind(kind int) string {
	if kind == Genre {
		return "genre"
	}
	return "actor"
}

// Has returns an SQL condition: the item with id expression item has at
// least one name of this kind.
func Has(item string, kind int) string {
	return fmt.Sprintf(`(EXISTS (SELECT 1 FROM library_item_names hn WHERE hn.item_id=%[1]s AND hn.kind=%[2]d)
		OR EXISTS (SELECT 1 FROM library_item_tags ho WHERE ho.item_id=%[1]s AND ho.kind='%[3]s'))`, item, kind, oldKind(kind))
}

// Ranked returns an SQL query over the names of the items in a table
// expression: name, then sums for each aggregate over the rows of src with
// that name. item is the item id column of src, which is aliased s. An
// aggregate must be one that adds up over separate sets of items: COUNT(*),
// a SUM that is not NULL, or COUNT(DISTINCT) of the item.
//
// CROSS JOIN keeps SQLite from starting with every name of every item in the
// library, which takes minutes with a million items. The part over
// library_item_tags starts with Pending, so once that table is empty it
// costs nothing. With an earlier common table expression as src, both parts
// read the same rows.
func Ranked(src, item string, kind int, aggregates ...string) string {
	sums, cols, parts := "", "", ""
	for i, a := range aggregates {
		sums += fmt.Sprintf(", SUM(a%d)", i)
		cols += fmt.Sprintf(", a%d", i)
		parts += fmt.Sprintf(", %s AS a%d", a, i)
	}
	return fmt.Sprintf(`SELECT name%[1]s FROM (
		SELECT n.name AS name%[2]s FROM (SELECT t.name_id%[3]s FROM %[4]s s
			CROSS JOIN library_item_names t ON t.item_id=s.%[5]s AND t.kind=%[6]d GROUP BY t.name_id) g
			CROSS JOIN library_names n ON n.id=g.name_id
		UNION ALL SELECT o.name%[3]s FROM %[7]s CROSS JOIN %[4]s s
			CROSS JOIN library_item_tags o ON o.item_id=s.%[5]s AND o.kind='%[8]s' GROUP BY o.name)
		GROUP BY name`, sums, cols, parts, src, item, kind, pending, oldKind(kind))
}

// pending is a table expression with one row while library_item_tags still
// has rows to move, and none afterwards.
const pending = `(SELECT 1 FROM library_item_tags LIMIT 1)`

// Execer runs a statement in the caller's write transaction. Set uses few
// different statements, so one that keeps them prepared saves time.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Set replaces the names of an item. fresh says the item was just inserted,
// so it has none yet.
func Set(ctx context.Context, tx Execer, item int64, fresh bool, genres, actors []string) error {
	if !fresh {
		for _, q := range []string{`DELETE FROM library_item_names WHERE item_id=?`, `DELETE FROM library_item_tags WHERE item_id=?`} {
			if _, err := tx.ExecContext(ctx, q, item); err != nil {
				return err
			}
		}
	}
	for _, name := range genres {
		if err := add(ctx, tx, item, Genre, name); err != nil {
			return err
		}
	}
	for _, name := range actors {
		if err := add(ctx, tx, item, Actor, name); err != nil {
			return err
		}
	}
	return nil
}

func add(ctx context.Context, tx Execer, item int64, kind int, name string) error {
	// Nearly every name is known already and takes one statement. A name
	// marked unused goes the long way, which clears the mark: see Prune.
	link := func() (int64, error) {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO library_item_names(item_id,kind,name_id)
			SELECT ?, kind, id FROM library_names WHERE kind=? AND name=? AND unused=0`, item, kind, name)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	if n, err := link(); err != nil || n > 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO library_names(kind,name) VALUES(?,?)
		ON CONFLICT(kind,name) DO UPDATE SET unused=0 WHERE unused<>0`, kind, name); err != nil {
		return err
	}
	_, err := link()
	return err
}
