// Package migrations embeds the IP quality schema migrations.
package migrations

import "embed"

// FS contains the SQL migrations at its root.
//
//go:embed *.sql
var FS embed.FS
