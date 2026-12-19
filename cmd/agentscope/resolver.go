package main

import (
	"context"
	"path/filepath"

	"github.com/resonaaaaa/AgentScope/diff"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type snapshotReader interface {
	Snapshot(context.Context, string) (recording.Snapshot, error)
}

// Each command opens at most one pool. File-only commands never inspect database settings.
type resolver struct {
	store   snapshotReader
	dbErr   error
	closeDB func()
}

func (r *resolver) open(ctx context.Context, needed bool) error {
	if needed && r.store == nil && r.dbErr == nil {
		r.store, r.closeDB, r.dbErr = connect(ctx)
	}
	return r.dbErr
}

func (r *resolver) close() {
	if r.closeDB != nil {
		r.closeDB()
		r.closeDB = nil
	}
}

func (r *resolver) load(ctx context.Context, s source) (snapshotfile.LoadedSnapshot, error) {
	if s.kind == "snapshot" {
		return loadSnapshotFile(ctx, s.reference)
	}
	if err := r.open(ctx, true); err != nil {
		return snapshotfile.LoadedSnapshot{}, err
	}
	snap, err := r.store.Snapshot(ctx, s.reference)
	return snapshotfile.LoadedSnapshot{Snapshot: snap}, err
}

func (r *resolver) diffInput(ctx context.Context, s source) (diff.Input, error) {
	loaded, err := r.load(ctx, s)
	if err != nil {
		return diff.Input{}, err
	}
	trace, err := inspect.Build(loaded.Snapshot)
	return diff.Input{Trace: trace, Format: loaded.Format}, err
}

func (r *resolver) suiteSource(ctx context.Context, base string, input regression.Source) (regression.Resolution, error) {
	s := source{"run", input.RunID}
	if input.Kind != regression.RunSource {
		path := input.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		s = source{"snapshot", path}
	}
	loaded, err := r.load(ctx, s)
	return regression.Resolution{Snapshot: loaded.Snapshot, Format: loaded.Format}, err
}
