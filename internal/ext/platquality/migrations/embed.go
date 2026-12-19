// Package migrations embeds the platform quality rule schema migrations.
package migrations

import "embed"

// FS contains the SQL migrations at its root.
//
//go:embed *.sql
var FS embed.FS
