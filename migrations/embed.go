// Package migrations embeds the SQL files. Each file must be safe to run more than once.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
