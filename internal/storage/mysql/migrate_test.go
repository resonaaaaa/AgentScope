// Test coverage:
// - Embedded iofs migration source validation and DSN preflight checks for golang-migrate.
package mysql

import (
	"context"
	"io"
	"testing"

	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/resonaaaaa/AgentScope/storage/mysql/migrations"
)

func TestEmbeddedMigrationsSource(t *testing.T) {
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("iofs.New: %v", err)
	}
	defer src.Close()

	version, err := src.First()
	if err != nil || version != 1 {
		t.Fatalf("First() = %d, %v; want 1", version, err)
	}
	upReader, upID, err := src.ReadUp(version)
	if err != nil {
		t.Fatalf("ReadUp: %v", err)
	}
	upBytes, err := io.ReadAll(upReader)
	_ = upReader.Close()
	if err != nil || len(upBytes) == 0 || upID == "" {
		t.Fatalf("invalid up migration: id=%q len=%d err=%v", upID, len(upBytes), err)
	}

	downReader, downID, err := src.ReadDown(version)
	if err != nil {
		t.Fatalf("ReadDown: %v", err)
	}
	downBytes, err := io.ReadAll(downReader)
	_ = downReader.Close()
	if err != nil || len(downBytes) == 0 || downID == "" {
		t.Fatalf("invalid down migration: id=%q len=%d err=%v", downID, len(downBytes), err)
	}
}

func TestMigrateValidation(t *testing.T) {
	if err := MigrateUp(nil, "user@tcp(127.0.0.1:3306)/app"); err == nil {
		t.Fatal("accepted nil context")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := MigrateUp(canceled, "user@tcp(127.0.0.1:3306)/app"); err == nil {
		t.Fatal("accepted canceled context")
	}
	for _, dsn := range []string{"", "not-a-dsn", "user:pass@tcp(127.0.0.1:3306)/"} {
		if err := MigrateUp(context.Background(), dsn); err == nil {
			t.Fatalf("accepted invalid DSN %q", dsn)
		}
		if err := MigrateDown(context.Background(), dsn, 0); err == nil {
			t.Fatalf("MigrateDown accepted invalid DSN %q", dsn)
		}
	}
}
