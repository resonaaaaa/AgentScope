package replay

import (
	"context"
	"io"

	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

// SnapshotLoader loads a self-contained snapshot from an open stream.
type SnapshotLoader interface {
	Load(context.Context, io.Reader) (snapshotfile.LoadedSnapshot, error)
}

// OpenFileSession validates the file, its replay format, and session readiness.
func OpenFileSession(ctx context.Context, loader SnapshotLoader, src io.Reader) (*Session, error) {
	if ctx == nil || loader == nil || src == nil {
		return nil, invalidRecording("", 0, "file replay requires a context, loader, and reader")
	}
	loaded, err := loader.Load(ctx, src)
	if err != nil {
		return nil, err
	}
	if loaded.Format != snapshotfile.ReplaySnapshot {
		return nil, invalidRecording(loaded.Snapshot.Run.ID, 0, "file is not a replay snapshot")
	}
	return NewSession(loaded.Snapshot.Run, loaded.Snapshot.Events)
}
