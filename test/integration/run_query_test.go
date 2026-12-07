// Tests real MySQL cursor paging, filter boundaries, and index migration.
package integration

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/runquery"
)

func TestMySQLListRuns(t *testing.T) {
	ctx := phaseContext(t)
	_, db := prepareDatabase(t, ctx)
	store := newStore(t, db)
	var columns string
	if err := db.QueryRowContext(ctx, `SELECT GROUP_CONCAT(column_name ORDER BY seq_in_index)
 FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='runs'
 AND index_name='idx_runs_started_at_id'`).Scan(&columns); err != nil || columns != "started_at,id" {
		t.Fatalf("query index columns=%q: %v", columns, err)
	}

	config := productConfig("stub")
	anchor := newRun(t, db, config)
	agentType := anchor.ID
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	start := func(run recording.Run, agent string, at time.Time) {
		t.Helper()
		run.AgentType, run.StartedAt = agent, at
		if err := store.StartRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	same := []string{anchor.ID}
	start(anchor, agentType, base)
	for range 2 {
		run := newRun(t, db, config)
		start(run, agentType, base)
		same = append(same, run.ID)
	}
	slices.Sort(same)
	slices.Reverse(same)
	newer := newRun(t, db, config)
	start(newer, agentType, base.Add(time.Microsecond))
	answer := &agentscope.Message{Role: agentscope.RoleAssistant, Content: "ok"}
	if err := store.FinishRun(ctx, newer.ID, answer, nil); err != nil {
		t.Fatal(err)
	}
	older := newRun(t, db, config)
	start(older, agentType, base.Add(-time.Microsecond))
	if err := store.FinishRun(ctx, older.ID, nil, errors.New("agent failed")); err != nil {
		t.Fatal(err)
	}
	start(newRun(t, db, config), "other-"+agentType, base)

	filter := runquery.RunFilter{AgentType: agentType, Limit: 2}
	var ids []string
	for range 3 {
		page, err := store.ListRuns(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range page.Runs {
			ids = append(ids, run.ID)
		}
		if page.NextCursor != nil {
			last := page.Runs[len(page.Runs)-1]
			if page.NextCursor.ID != last.ID || !page.NextCursor.StartedAt.Equal(last.StartedAt) {
				t.Fatal("cursor does not point to last row")
			}
		}
		filter.Cursor = page.NextCursor
		if filter.Cursor == nil {
			break
		}
	}
	want := append([]string{newer.ID}, same...)
	want = append(want, older.ID)
	if !slices.Equal(ids, want) || filter.Cursor != nil {
		t.Fatalf("pages=%v, want %v", ids, want)
	}

	for _, tt := range []struct {
		name   string
		filter runquery.RunFilter
		want   []string
	}{
		{"succeeded", runquery.RunFilter{AgentType: agentType, Status: recording.RunSucceeded}, []string{newer.ID}},
		{"failed", runquery.RunFilter{AgentType: agentType, Status: recording.RunFailed}, []string{older.ID}},
		{"pending", runquery.RunFilter{AgentType: agentType, RecordingStatus: recording.RecordingPending}, same},
		{"complete", runquery.RunFilter{AgentType: agentType, RecordingStatus: recording.RecordingComplete}, []string{newer.ID, older.ID}},
		{"exact lower and fractional upper", runquery.RunFilter{AgentType: agentType, StartedAtFrom: new(base), StartedAtTo: new(base.Add(time.Nanosecond))}, same},
		{"fractional lower", runquery.RunFilter{AgentType: agentType, StartedAtFrom: new(base.Add(time.Nanosecond))}, []string{newer.ID}},
		{"exact upper", runquery.RunFilter{AgentType: agentType, StartedAtTo: new(base)}, []string{older.ID}},
		{"empty", runquery.RunFilter{AgentType: agentType + "-absent"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.filter.Limit = 20
			page, err := store.ListRuns(ctx, tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, run := range page.Runs {
				ids = append(ids, run.ID)
			}
			if !slices.Equal(ids, tt.want) || page.NextCursor != nil {
				t.Fatalf("rows=%v, want %v", ids, tt.want)
			}
		})
	}
	for _, invalid := range []runquery.RunFilter{
		{}, {Limit: 101}, {Limit: 1, Status: "unknown"}, {Limit: 1, RecordingStatus: "unknown"},
		{Limit: 1, Cursor: &runquery.RunCursor{StartedAt: base}},
		{Limit: 1, StartedAtFrom: new(base), StartedAtTo: new(base)},
		{Limit: 1, StartedAtFrom: new(time.Time)},
	} {
		if _, err := store.ListRuns(ctx, invalid); err == nil {
			t.Fatalf("accepted invalid filter %#v", invalid)
		}
	}
	if _, err := store.Snapshot(ctx, anchor.ID+"-absent"); !errors.Is(err, recording.ErrRunNotFound) {
		t.Fatalf("missing run returned %v", err)
	}
}
