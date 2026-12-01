// Test coverage:
// - ReplayRun preconditions, input/config mismatches, and first-error preservation.
// - ReplayRun outcome verification for succeeded/failed runs and unconsumed events.
// - RecordedCallError semantic restoration and fallback formatting.
package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

type stubSemanticError struct {
	kind agentscope.ErrorKind
	code string
	msg  string
}

func (e stubSemanticError) Error() string                 { return e.msg }
func (e stubSemanticError) ErrorKind() agentscope.ErrorKind { return e.kind }
func (e stubSemanticError) ErrorCode() string               { return e.code }

func acceptConfig(json.RawMessage) error { return nil }

func TestReplayRunPreconditionsAndMismatches(t *testing.T) {
	run, events := sessionFixture()
	run.Input = "find item"
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	noop := func(context.Context) (agentscope.Message, error) {
		t.Fatal("execute should not be called when preconditions fail")
		return agentscope.Message{}, nil
	}

	for _, tt := range []struct {
		name    string
		ctx     context.Context
		session *replay.Session
		compare replay.ConfigComparer
		execute func(context.Context) (agentscope.Message, error)
	}{
		{"nil context", nil, session, acceptConfig, noop},
		{"nil session", t.Context(), nil, acceptConfig, noop},
		{"nil config comparer", t.Context(), session, nil, noop},
		{"nil execute", t.Context(), session, acceptConfig, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := replay.ReplayRun(tt.ctx, tt.session, run.Input, tt.compare, tt.execute)
			replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)
		})
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := replay.ReplayRun(canceled, session, run.Input, acceptConfig, noop); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ReplayRun = %v", err)
	}

	_, err = replay.ReplayRun(t.Context(), session, "different input", acceptConfig, noop)
	failure := replayFailure(t, err, replay.ErrKindInputMismatch, run.ID, 0)
	if failure.Mismatch == nil || failure.Mismatch.Field != "input" {
		t.Fatalf("input mismatch = %#v", failure)
	}

	cfgErr := errors.New("model changed")
	_, err = replay.ReplayRun(t.Context(), session, run.Input, func(raw json.RawMessage) error {
		if string(raw) != string(run.Config) {
			t.Fatalf("config = %s", raw)
		}
		return cfgErr
	}, noop)
	replayFailure(t, err, replay.ErrKindConfigMismatch, run.ID, 0)
	if !errors.Is(err, cfgErr) {
		t.Fatalf("config cause was lost: %v", err)
	}
}

func TestReplayRunPreservesFirstReplayError(t *testing.T) {
	run, events := sessionFixture()
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	_, err = replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(ctx context.Context) (agentscope.Message, error) {
		badReq := *events[1].ModelInput
		badReq.Model = "wrong-model"
		_, err := model.Generate(ctx, badReq)
		return agentscope.Message{}, fmt.Errorf("agent model call: %w", err)
	})
	failure := replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 2)
	if failure.Mismatch == nil || failure.Mismatch.Field != "model" {
		t.Fatalf("expected first mismatch on model, got %#v", failure)
	}
}

func TestReplayRunSucceededAndOutcomeFailures(t *testing.T) {
	t.Run("succeeded run", func(t *testing.T) {
		run, events := sessionFixture()
		session, err := replay.NewSession(run, events)
		if err != nil {
			t.Fatal(err)
		}
		model, _ := replay.NewReplayModel(session)
		tool, _ := replay.NewReplayToolExecutor("lookup", session)

		result, err := replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(ctx context.Context) (agentscope.Message, error) {
			if _, err := model.Generate(ctx, *events[1].ModelInput); err != nil {
				return agentscope.Message{}, err
			}
			if _, err := tool.Execute(ctx, events[3].ToolInput); err != nil {
				return agentscope.Message{}, err
			}
			return *run.Output, nil
		})
		if err != nil || result.AgentErr != nil || !reflect.DeepEqual(result.Output, *run.Output) {
			t.Fatalf("succeeded ReplayRun = %#v, %v", result, err)
		}
	})

	t.Run("succeeded run returning error", func(t *testing.T) {
		run, events := sessionFixture()
		session, err := replay.NewSession(run, events)
		if err != nil {
			t.Fatal(err)
		}
		agentErr := errors.New("unexpected failure")
		_, err = replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(context.Context) (agentscope.Message, error) {
			return agentscope.Message{}, agentErr
		})
		replayFailure(t, err, replay.ErrKindResultMismatch, run.ID, run.LastSequence)
		if !errors.Is(err, agentErr) {
			t.Fatalf("agent error cause lost: %v", err)
		}
	})

	t.Run("succeeded run with different output", func(t *testing.T) {
		run, events := sessionFixture()
		session, err := replay.NewSession(run, events)
		if err != nil {
			t.Fatal(err)
		}
		_, err = replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(context.Context) (agentscope.Message, error) {
			return agentscope.Message{Role: agentscope.RoleAssistant, Content: "different"}, nil
		})
		failure := replayFailure(t, err, replay.ErrKindResultMismatch, run.ID, run.LastSequence)
		if failure.Mismatch == nil || failure.Mismatch.Field != "output.content" {
			t.Fatalf("output mismatch = %#v", failure)
		}
	})

	t.Run("early exit leaves unconsumed events", func(t *testing.T) {
		run, events := sessionFixture()
		session, err := replay.NewSession(run, events)
		if err != nil {
			t.Fatal(err)
		}
		_, err = replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(context.Context) (agentscope.Message, error) {
			return *run.Output, nil
		})
		replayFailure(t, err, replay.ErrKindUnconsumedEvents, run.ID, 2)
	})
}

func TestReplayRunFailedRunSemantics(t *testing.T) {
	newFailedSession := func(t *testing.T, recordedErr *recording.RecordedError) (recording.Run, []recording.ExecutionEvent, *replay.Session) {
		t.Helper()
		run, events := sessionFixture()
		run.Status = recording.RunFailed
		run.Output = nil
		run.Error = recordedErr
		last := &events[len(events)-1]
		last.Output = nil
		last.Error = recordedErr
		session, err := replay.NewSession(run, events)
		if err != nil {
			t.Fatal(err)
		}
		return run, events, session
	}

	t.Run("reproduces failure with matching kind and code", func(t *testing.T) {
		recorded := &recording.RecordedError{Kind: agentscope.ErrorKindProvider, Code: "deepseek.http.429", Message: "original"}
		run, events, session := newFailedSession(t, recorded)
		model, _ := replay.NewReplayModel(session)
		tool, _ := replay.NewReplayToolExecutor("lookup", session)

		reproduced := stubSemanticError{kind: agentscope.ErrorKindProvider, code: "deepseek.http.429", msg: "different message"}
		result, err := replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(ctx context.Context) (agentscope.Message, error) {
			if _, err := model.Generate(ctx, *events[1].ModelInput); err != nil {
				return agentscope.Message{}, err
			}
			if _, err := tool.Execute(ctx, events[3].ToolInput); err != nil {
				return agentscope.Message{}, err
			}
			return agentscope.Message{}, reproduced
		})
		if err != nil {
			t.Fatalf("expected faithful failure replay to succeed, got %v", err)
		}
		if !errors.Is(result.AgentErr, reproduced) {
			t.Fatalf("result.AgentErr = %v, want %v", result.AgentErr, reproduced)
		}
	})

	t.Run("rejects nil error or mismatched kind/code", func(t *testing.T) {
		recorded := &recording.RecordedError{Kind: agentscope.ErrorKindProvider, Code: "deepseek.http.429", Message: "rate limited"}
		for _, tt := range []struct {
			name     string
			agentErr error
		}{
			{"nil error", nil},
			{"different kind", stubSemanticError{kind: agentscope.ErrorKindTool, code: "deepseek.http.429"}},
			{"different code", stubSemanticError{kind: agentscope.ErrorKindProvider, code: "deepseek.http.500"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				run, _, session := newFailedSession(t, recorded)
				_, err := replay.ReplayRun(t.Context(), session, run.Input, acceptConfig, func(context.Context) (agentscope.Message, error) {
					return agentscope.Message{}, tt.agentErr
				})
				replayFailure(t, err, replay.ErrKindResultMismatch, run.ID, run.LastSequence)
			})
		}
	})
}

func TestRecordedCallErrorSemantics(t *testing.T) {
	canceled := replay.NewRecordedCallError(recording.RecordedError{
		Kind: agentscope.ErrorKindCanceled, Code: "canceled", Message: "context canceled",
	})
	if canceled.Error() != "context canceled" || canceled.ErrorKind() != agentscope.ErrorKindCanceled || canceled.ErrorCode() != "canceled" {
		t.Fatalf("unexpected canceled error fields: %#v", canceled)
	}
	if !errors.Is(canceled, context.Canceled) || errors.Is(canceled, context.DeadlineExceeded) {
		t.Fatalf("canceled Is() mismatch")
	}

	timeout := replay.NewRecordedCallError(recording.RecordedError{
		Kind: agentscope.ErrorKindTimeout, Code: "timeout",
	})
	if timeout.Error() != "recorded call failed" {
		t.Fatalf("empty message fallback = %q", timeout.Error())
	}
	if !errors.Is(timeout, context.DeadlineExceeded) || errors.Is(timeout, context.Canceled) {
		t.Fatalf("timeout Is() mismatch")
	}

	provider := replay.NewRecordedCallError(recording.RecordedError{
		Kind: agentscope.ErrorKindProvider, Code: "deepseek.http.500",
	})
	if errors.Is(provider, context.Canceled) || errors.Is(provider, context.DeadlineExceeded) {
		t.Fatalf("provider error should not match context errors")
	}
}
