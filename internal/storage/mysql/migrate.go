package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	mysqlmigrate "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/resonaaaaa/AgentScope/storage/mysql/migrations"
)

// MigrateUp applies all pending embedded up migrations to the target MySQL database.
func MigrateUp(ctx context.Context, dsn string) error {
	return runMigration(ctx, dsn, func(m *migrate.Migrate) error {
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return nil
	})
}

// MigrateDown rolls back applied migrations. When steps <= 0, all applied migrations are rolled back.
func MigrateDown(ctx context.Context, dsn string, steps int) error {
	return runMigration(ctx, dsn, func(m *migrate.Migrate) error {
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

func runMigration(ctx context.Context, dsn string, action func(*migrate.Migrate) error) error {
	if ctx == nil {
		return errors.New("migration context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		return errors.New("migration DSN must specify a valid MySQL connection and database")
	}
	// MultiStatements is required because each up/down SQL file can contain multiple DDL statements.
	config.MultiStatements = true
	if config.Timeout == 0 {
		config.Timeout = 5 * time.Second
	}
	if config.ReadTimeout == 0 {
		config.ReadTimeout = 10 * time.Second
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = 10 * time.Second
	}
	connector, err := mysqldriver.NewConnector(config)
	if err != nil {
		return errors.New("cannot configure MySQL migration connection")
	}
	db := sql.OpenDB(connector)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return fmt.Errorf("connect MySQL migrator: %w", err)
	}

	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("load embedded migrations: %w", err)
	}
	driver, err := mysqlmigrate.WithInstance(db, &mysqlmigrate.Config{})
	if err != nil {
		_ = src.Close()
		_ = db.Close()
		return fmt.Errorf("create MySQL migration driver: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "mysql", driver)
	if err != nil {
		srcErr, dbErr := src.Close(), driver.Close()
		return errors.Join(fmt.Errorf("create migrator: %w", err), srcErr, dbErr)
	}
	runErr := action(m)
	srcErr, dbErr := m.Close()
	return errors.Join(runErr, srcErr, dbErr)
}
