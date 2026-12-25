package mysql

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"io/fs"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	"github.com/resonaaaaa/AgentScope/internal/dbmigration"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

//go:embed migrations/*.sql
var migrations embed.FS

func MigrateUp(ctx context.Context, dsn string) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	return dbmigration.Run(ctx, dsn, files, "runtime_schema_migrations", func(m *migrate.Migrate) error {
		err := m.Up()
		if errors.Is(err, migrate.ErrNoChange) {
			return nil
		}
		return err
	})
}

type Store struct {
	db         *sql.DB
	heartbeats *heartbeatCollector
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		return nil, errors.New("invalid runtime DSN")
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = false
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(32)
	db.SetMaxIdleConns(8)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, storage(err)
	}
	return &Store{db: db, heartbeats: newHeartbeatCollector(db)}, nil
}

func (s *Store) Close() error {
	if s.heartbeats != nil {
		s.heartbeats.close(5 * time.Second)
	}
	return s.db.Close()
}

func storage(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return d.ErrTaskNotFound
	}
	return errors.Join(d.ErrStorageUnavailable, err)
}

type tx struct {
	*sql.Tx
	events *[]string
}

func (s *Store) WithinTx(ctx context.Context, fn func(ports.Tx) error) error {
	tr, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return storage(err)
	}
	defer tr.Rollback()
	var events []string
	if err = fn(tx{tr, &events}); err != nil {
		return err
	}
	if err = tr.Commit(); err != nil {
		return storage(err)
	}
	for _, kind := range events {
		telemetry.Committed(ctx, kind)
	}
	return nil
}

// The unique key locks an existing row even on the no-op duplicate path.
// Expired bindings are replaced under the same lock as creation.
func (t tx) Reserve(ctx context.Context, r d.IdempotencyRecord) (d.IdempotencyRecord, error) {
	_, err := t.ExecContext(ctx, `INSERT INTO task_idempotency
 (owner_id,idempotency_key,request_hash,task_id,created_at,expires_at) VALUES(?,?,?,?,?,?)
 ON DUPLICATE KEY UPDATE task_id=task_id`, r.OwnerID, r.Key, r.RequestHash, r.TaskID, r.CreatedAt, r.ExpiresAt)
	if err != nil {
		return r, storage(err)
	}
	old := r
	err = t.QueryRowContext(ctx, `SELECT request_hash,task_id,created_at,expires_at FROM task_idempotency WHERE owner_id=? AND idempotency_key=? FOR UPDATE`, r.OwnerID, r.Key).Scan(&old.RequestHash, &old.TaskID, &old.CreatedAt, &old.ExpiresAt)
	if err != nil {
		return r, storage(err)
	}
	if old.ExpiresAt.After(r.CreatedAt) {
		return old, nil
	}
	_, err = t.ExecContext(ctx, `UPDATE task_idempotency SET request_hash=?,task_id=?,created_at=?,expires_at=? WHERE owner_id=? AND idempotency_key=?`, r.RequestHash, r.TaskID, r.CreatedAt, r.ExpiresAt, r.OwnerID, r.Key)
	return r, storage(err)
}

func (t tx) Insert(ctx context.Context, v d.Task) error {
	input, config := []byte(v.Input), []byte(v.Config)
	external := len(input)+len(config) > 64<<10
	if external {
		input = nil
		config = nil
	}
	parent, state := telemetry.Fields(ctx, false)
	_, err := t.ExecContext(ctx, `INSERT INTO tasks(id,owner_id,agent_type,agent_version,schema_version,input,config,
 priority,max_attempts,timeout_seconds,deadline_at,status,version,created_at,updated_at,traceparent,tracestate)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, v.ID, v.OwnerID, v.AgentType, v.AgentVersion, v.SchemaVersion, input, config, v.Policy.Priority, v.Policy.MaxAttempts, v.Policy.TimeoutSeconds, v.Policy.Deadline, v.Status, v.Version, v.CreatedAt, v.UpdatedAt, parent, state)
	if err == nil && external {
		_, err = t.ExecContext(ctx, "INSERT INTO task_payloads(task_id,input,config) VALUES(?,?,?)", v.ID, []byte(v.Input), []byte(v.Config))
	}
	return storage(err)
}

func (t tx) Update(ctx context.Context, v d.Task, prev d.TaskStatus, version uint64) error {
	res, err := t.ExecContext(ctx, `UPDATE tasks SET status=?,version=version+1,fencing_token=?,attempt_count=?,error_code=?,updated_at=?,started_at=?,finished_at=?,current_attempt_id=?
 WHERE id=? AND owner_id=? AND status=? AND version=?`, v.Status, v.FencingToken, v.AttemptCount, v.ErrorCode, v.UpdatedAt, v.StartedAt, v.FinishedAt, v.CurrentAttemptID, v.ID, v.OwnerID, prev, version)
	if err != nil {
		return storage(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage(err)
	}
	if n != 1 {
		return d.ErrTaskStateConflict
	}
	return nil
}

func (t tx) Append(ctx context.Context, e d.TaskEvent) error {
	*t.events = append(*t.events, e.Type)
	// The task row is exclusively locked for the entire state change.
	if err := t.QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM task_events WHERE task_id=?", e.TaskID).Scan(&e.Sequence); err != nil {
		return storage(err)
	}
	_, err := t.ExecContext(ctx, "INSERT INTO task_events(id,task_id,sequence,event_type,payload,created_at) VALUES(?,?,?,?,?,?)", e.ID, e.TaskID, e.Sequence, e.Type, []byte(e.Payload), e.CreatedAt)
	return storage(err)
}

func (t tx) Enqueue(ctx context.Context, e d.TaskEvent) error {
	_, err := t.ExecContext(ctx, "INSERT INTO outbox_events(id,event_id,available_at,created_at) VALUES(?,?,?,?)", d.NewID(), e.ID, e.CreatedAt, e.CreatedAt)
	return storage(err)
}
