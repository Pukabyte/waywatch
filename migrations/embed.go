// Package migrations embeds the versioned SQL schema migrations.
//
// Files are named NNNN_description.sql and applied in numeric order, each in
// its own transaction. Never edit a migration that has been released; add a
// new one instead.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
