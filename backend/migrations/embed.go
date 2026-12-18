// Package migrations embeds the SQL migration files into the API binary,
// so deployments never depend on files being present on disk.
package migrations

import "embed"

// FS holds every *.sql file in this directory.
//
//go:embed *.sql
var FS embed.FS
