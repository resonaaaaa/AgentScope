package research

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type provider struct {
	calls  atomic.Int32
	stream func(context.Context, []*schema.Message) (*schema.StreamReader[*schema.Message], error)
}

func (p *provider) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return p, nil }
func (p *provider) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	p.calls.Add(1)
	return nil, errors.New("unexpected Generate")
}
func (p *provider) Stream(ctx context.Context, input []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	p.calls.Add(1)
	if p.stream != nil {
		return p.stream(ctx, input)
	}
	return Mock{}.Stream(ctx, input)
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func agent(t *testing.T, p *provider, before func(context.Context, string) error) *Agent {
	t.Helper()
	tools, err := buildTools(before)
	must(t, err)
	a, err := New(t.Context(), p, "mock", tools)
	must(t, err)
	return a
}

type snapshot []as.ExecutionEvent

func (s snapshot) Snapshot(context.Context, string) ([]as.ExecutionEvent, error) { return s, nil }

func TestThreeModes(t *testing.T) {
	ctx := t.Context()
	var toolCalls atomic.Int32
	var replay atomic.Bool
	p := &provider{stream: func(ctx context.Context, msgs []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
		if replay.Load() {
			return nil, errors.New("real provider in replay")
		}
		return Mock{}.Stream(ctx, msgs)
	}}
	a := agent(t, p, func(context.Context, string) error {
		toolCalls.Add(1)
		if replay.Load() {
			return errors.New("real tool in replay")
		}
		return nil
	})
	live, err := a.Run(ctx, as.ScopeConfig{Mode: as.ModeLive}, "", Question, nil)
	must(t, err)
	store := new(recording.InMemoryRecorder).SDK()
	result, err := a.Run(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", Question, nil)
	must(t, err)
	if result.Models != 3 || result.Tools != 4 || !strings.Contains(result.Answer, "25.0%") || live.Answer != result.Answer || p.calls.Load() != 6 || toolCalls.Load() != 8 {
		t.Fatal(result)
	}
	events, err := store.Snapshot(ctx, result.RunID)
	must(t, err)
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Kind]++
	}
	if len(events) != 22 || counts[as.EventModelStreamChunk] != 6 || counts[as.EventModelCallFinished] != 3 || counts[as.EventToolCallFinished] != 4 {
		t.Fatal(counts)
	}
	assertOutcome(t, events, as.RunStatusSucceeded)
	var buf bytes.Buffer
	must(t, snapshotfile.WriteSDKSnapshot(&buf, events))
	source, err := snapshotfile.LoadSDKSnapshot(ctx, &buf)
	must(t, err)
	replay.Store(true)
	p.calls.Store(0)
	toolCalls.Store(0)
	run := func(reader as.SnapshotReader, question string) (Result, error) {
		return a.Run(ctx, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: reader}, result.RunID, question, nil)
	}
	for _, tc := range []struct {
		reader as.SnapshotReader
		input  string
	}{
		{source, "changed"}, {snapshot(events[:1]), Question}, {snapshot(events[:5]), Question},
	} {
		if _, err = run(tc.reader, tc.input); !errors.Is(err, as.ErrReplayMismatch) {
			t.Fatal(err)
		}
	}
	// Append an additional valid call with a distinct stable key before RunFinished.
	extra := snapshot(append([]as.ExecutionEvent{}, events[:len(events)-1]...))
	for _, e := range events[1:5] {
		e.Sequence = uint64(len(extra) + 1)
		e.EventID += "extra"
		e.CallID += "extra"
		e.Payload = bytes.ReplaceAll(e.Payload, []byte("planner/step-1"), []byte("planner/step-4"))
		extra = append(extra, e)
	}
	end := events[len(events)-1]
	end.Sequence = uint64(len(extra) + 1)
	extra = append(extra, end)
	if _, err = run(extra, Question); !errors.Is(err, ErrIncompleteReplay) {
		t.Fatal(err)
	}
	restored, err := run(source, Question)
	must(t, err)
	if restored.Answer != result.Answer || restored.Status != as.RunStatusSucceeded || p.calls.Load() != 0 || toolCalls.Load() != 0 {
		t.Fatal(restored, p.calls.Load(), toolCalls.Load())
	}
}

func assertOutcome(t *testing.T, events []as.ExecutionEvent, status as.RunStatus) {
	t.Helper()
	last := events[len(events)-1]
	var outcome as.RunOutcome
	must(t, json.Unmarshal(last.Payload, &outcome))
	if last.Kind != as.EventRunFinished || outcome.Status != status {
		t.Fatal(last.Kind, outcome)
	}
	if outcome.Error == nil {
		if status == as.RunStatusFailed {
			t.Fatal("failed run without error")
		}
	} else if status == as.RunStatusSucceeded || strings.TrimSpace(outcome.Error.Code) == "" || strings.TrimSpace(outcome.Error.Message) == "" {
		t.Fatal("invalid outcome", outcome)
	}
}
