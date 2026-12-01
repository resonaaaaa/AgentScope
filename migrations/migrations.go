package migrations

import "embed"

// Files embeds versioned *.up.sql and *.down.sql migration scripts.
//
//go:embed *.sql
var Files embed.FS
