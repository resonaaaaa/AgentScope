// Package migrations preserves the original import path for embedded MySQL scripts.
package migrations

import mysqlmigrations "github.com/resonaaaaa/AgentScope/storage/mysql/migrations"

// Files contains the same up and down scripts as the storage package.
var Files = mysqlmigrations.Files
