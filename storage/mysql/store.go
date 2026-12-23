// Package mysql exposes the SDK event store. Schema changes are always explicit.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	driver "github.com/go-sql-driver/mysql"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	backend "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/storage/query"
)

var ErrClosed = errors.New("mysql event store is closed")

// Store permits concurrent calls. Close waits for active operations.
type Store struct {
	mu       sync.RWMutex
	sdk      *backend.SDKStore
	owned    *sql.DB
	closeErr error
}

var _ as.Recorder = (*Store)(nil)
var _ as.SnapshotReader = (*Store)(nil)

// New borrows a pool. The caller must keep it open until all operations finish.
func New(db *sql.DB) (*Store, error) {
	return newStore(context.Background(), db)
}
func newStore(ctx context.Context, db *sql.DB) (*Store, error) {
	r, err := backend.New(ctx, db)
	if err != nil {
		return nil, err
	}
	return &Store{sdk: r}, nil
}

// Open creates and verifies a pool owned by the returned Store.
func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		return nil, errors.New("mysql store requires a valid DSN and database")
	}
	c, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, errors.New("invalid mysql connector configuration")
	}
	db := sql.OpenDB(c)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	s, err := newStore(ctx, db)
	if err != nil {
		db.Close()
		return nil, err
	}
	s.owned = db
	return s, nil
}

func (s *Store) Append(ctx context.Context, e as.ExecutionEvent) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sdk == nil {
		return ErrClosed
	}
	return s.sdk.Append(ctx, e)
}

func (s *Store) Snapshot(ctx context.Context, id string) ([]as.ExecutionEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sdk == nil {
		return nil, ErrClosed
	}
	return s.sdk.Snapshot(ctx, id)
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sdk != nil {
		s.sdk = nil
		if s.owned != nil {
			s.closeErr = s.owned.Close()
		}
	}
	return s.closeErr
}

// MigrateUp applies pending migrations on a separate connection.
func MigrateUp(ctx context.Context, dsn string) error { return backend.MigrateUp(ctx, dsn) }

func (s *Store) ListRuns(ctx context.Context, f query.Filter) (query.Page, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sdk == nil {
		return query.Page{}, ErrClosed
	}
	return s.sdk.ListRuns(ctx, f)
}
