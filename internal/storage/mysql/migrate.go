package mysql

import (
	"context"
	"database/sql"
	"errors"

	"github.com/golang-migrate/migrate/v4"
	"github.com/resonaaaaa/AgentScope/internal/dbmigration"
	"github.com/resonaaaaa/AgentScope/storage/mysql/migrations"
)

// MigrateUp applies all pending embedded up migrations to the target MySQL database.
func MigrateUp(ctx context.Context, dsn string) error {
	if ctx == nil {
		return errors.New("nil migration context")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = checkSchema(ctx, db, true); err != nil {
		return err
	}
	return dbmigration.Run(ctx, dsn, migrations.Files, "recording_schema_migrations", func(m *migrate.Migrate) error {
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return nil
	})
}

func checkSchema(ctx context.Context, db *sql.DB, allowEmpty bool) error {
	var old, tables, fields int
	err := db.QueryRowContext(ctx, `SELECT
(SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('runs','execution_events','schema_migrations')),
(SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('sdk_runs','sdk_events')),
(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='sdk_runs' AND column_name IN ('started_ns','finished_ns','pending','complete','agent_type','agent_version','status'))`).Scan(&old, &tables, &fields)
	if err != nil {
		return err
	}
	if old > 0 || tables != 0 && fields != 7 {
		return errors.New("incompatible recording schema: migrate an empty database and re-record")
	}
	if !allowEmpty && tables != 2 {
		return errors.New("recording schema missing: migrate before opening")
	}
	return nil
}
