package runquery

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/resonaaaaa/AgentScope/recording"
)

const DefaultLimit = 20

type RunCursor struct {
	StartedAt time.Time `json:"started_at"`
	ID        string    `json:"id"`
}

type RunPage struct {
	Runs       []recording.RunSummary `json:"runs"`
	NextCursor *RunCursor             `json:"next_cursor,omitempty"`
}

type RunFilter struct {
	AgentType       string
	Status          recording.RunStatus
	RecordingStatus recording.RecordingStatus
	StartedAtFrom   *time.Time
	StartedAtTo     *time.Time
	Limit           int
	Cursor          *RunCursor
}

type RunLister interface {
	ListRuns(context.Context, RunFilter) (RunPage, error)
}

func (f RunFilter) Validate() error {
	if f.Limit < 1 || f.Limit > 100 {
		return errors.New("limit must be in 1–100")
	}
	switch f.Status {
	case "", recording.RunRunning, recording.RunSucceeded, recording.RunFailed:
	default:
		return errors.New("unknown run status")
	}
	switch f.RecordingStatus {
	case "", recording.RecordingPending, recording.RecordingComplete, recording.RecordingFailed:
	default:
		return errors.New("unknown recording status")
	}
	if f.StartedAtFrom != nil && f.StartedAtFrom.IsZero() || f.StartedAtTo != nil && f.StartedAtTo.IsZero() {
		return errors.New("time bounds cannot be zero")
	}
	if f.StartedAtFrom != nil && f.StartedAtTo != nil && !f.StartedAtFrom.Before(*f.StartedAtTo) {
		return errors.New("from must be earlier than to")
	}
	if f.Cursor != nil && (strings.TrimSpace(f.Cursor.ID) == "" || f.Cursor.StartedAt.IsZero() || f.Cursor.StartedAt.UnixNano()%1000 != 0) {
		return errors.New("cursor requires an ID and a nonzero time")
	}
	return nil
}

// CeilMicrosecond keeps both the inclusive lower and exclusive upper SQL bounds.
func CeilMicrosecond(t time.Time) time.Time {
	t = t.UTC()
	rounded := t.Truncate(time.Microsecond)
	if rounded.Before(t) {
		return rounded.Add(time.Microsecond)
	}
	return rounded
}
