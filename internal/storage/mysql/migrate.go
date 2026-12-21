package mysql

import (
	"context"
	"errors"

	"github.com/golang-migrate/migrate/v4"
	"github.com/resonaaaaa/AgentScope/internal/dbmigration"
	"github.com/resonaaaaa/AgentScope/storage/mysql/migrations"
)

// MigrateUp applies all pending embedded up migrations to the target MySQL database.
func MigrateUp(ctx context.Context, dsn string) error {
	return dbmigration.Run(ctx, dsn, migrations.Files, "", func(m *migrate.Migrate) error {
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return nil
	})
}

// MigrateDown rolls back applied migrations. When steps <= 0, all applied migrations are rolled back.
func MigrateDown(ctx context.Context, dsn string, steps int) error {
	return dbmigration.Run(ctx, dsn, migrations.Files, "", func(m *migrate.Migrate) error {
		var err error
		if steps <= 0 {
			err = m.Down()
		} else {
			err = m.Steps(-steps)
		}
		if err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return nil
	})
}
