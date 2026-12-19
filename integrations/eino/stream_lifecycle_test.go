package eino

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func finishAfterClose(t *testing.T, scope *as.Scope, run *as.Run) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := run.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusSucceeded})
		if !errors.Is(err, as.ErrRunHasActiveOperations) || time.Now().After(deadline) {
			must(t, err)
			break
		}
		time.Sleep(time.Millisecond)
	}
	must(t, scope.Close())
}

func TestStreamInterruption(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"close", as.ErrModelStreamClosed}, {"cancel", context.Canceled}, {"timeout", context.DeadlineExceeded}, {"idle", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
			stopped := make(chan struct{})
			entered := make(chan struct{})
			provider := streamFunc(func(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
				r, w := schema.Pipe[*schema.Message](0)
				go func() {
					defer close(stopped)
					defer w.Close()
					w.Send(&schema.Message{Content: "prefix"}, nil)
					<-ctx.Done()
				}()
				return schema.StreamReaderWithConvert(r, func(msg *schema.Message) (*schema.Message, error) {
					close(entered)
					<-ctx.Done()
					return nil, ctx.Err()
				}), nil
			})
			adapter, err := NewChatModel(provider, Config{})
			must(t, err)
			timeout := 4 * time.Second
			if tc.name == "timeout" {
				timeout = 150 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			reader, err := adapter.Stream(callContext(ctx, run, "k"), nil)
			must(t, err)
			defer reader.Close()
			if tc.name == "idle" {
				cancel()
			}
			done := make(chan error, 1)
			go func() { _, err := reader.Recv(); done <- err }()
			if tc.name != "idle" {
				select {
				case <-entered:
				case <-time.After(2 * time.Second):
					t.Fatal("provider read not entered")
				}
				if tc.name == "close" {
					reader.Close()
					reader.Close()
				}
				if tc.name == "cancel" {
					cancel()
				}
			}
			select {
			case err := <-done:
				requireError(t, err, tc.want)
			case <-time.After(2 * time.Second):
				t.Fatal("blocked consumer")
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("provider did not exit")
			}
			finishAfterClose(t, scope, run)
		})
	}
}

type rejectChunk struct{ as.Recorder }

func (r rejectChunk) Append(ctx context.Context, e as.ExecutionEvent) error {
	if e.Kind == as.EventModelStreamChunk {
		return io.ErrShortWrite
	}
	return r.Recorder.Append(ctx, e)
}

func TestStreamFailureReplay(t *testing.T) {
	providerErr := errors.New("provider failure")
	for _, tc := range []struct {
		name   string
		want   error
		prefix int
	}{
		{"read", providerErr, 1}, {"convert", ErrConversion, 1}, {"record", as.ErrRecording, 0},
		{"apply", as.ErrModelProtocol, 1}, {"complete", as.ErrModelProtocol, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := new(recording.InMemoryRecorder).SDK()
			var recorder as.Recorder = store
			if tc.name == "record" {
				recorder = rejectChunk{store}
			}
			scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: recorder}, "")
			source := run.ID()
			provider := streamFunc(func(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
				r, w := schema.Pipe[*schema.Message](3)
				w.Send(&schema.Message{Content: "prefix"}, nil)
				switch tc.name {
				case "read":
					w.Send(nil, providerErr)
				case "convert":
					w.Send(&schema.Message{Role: schema.User}, nil)
				case "apply":
					w.Send(&schema.Message{ToolCalls: []schema.ToolCall{delta(0, "one", "f", "{"), delta(0, "two", "f", "}")}}, nil)
				case "complete":
					w.Send(&schema.Message{ToolCalls: []schema.ToolCall{delta(0, "one", "f", "{")}}, nil)
				}
				w.Close()
				return r, nil
			})
			for _, mode := range []as.Mode{as.ModeRecord, as.ModeReplay} {
				var underlying model.BaseChatModel = provider
				if mode == as.ModeReplay {
					scope, run = newRun(t, as.ScopeConfig{Mode: mode, SnapshotReader: store}, source)
					underlying = nil
				}
				adapter, err := NewChatModel(underlying, Config{Model: "test"})
				must(t, err)
				reader, err := adapter.Stream(callContext(t.Context(), run, "k"), nil)
				must(t, err)
				for i := 0; i < tc.prefix; i++ {
					msg, err := reader.Recv()
					must(t, err)
					if _, ok := ModelCallRefFromMessage(msg); ok || i == 0 && msg.Content != "prefix" {
						t.Fatal(msg)
					}
				}
				msg, err := reader.Recv()
				if msg != nil || err == nil || errors.Is(err, io.EOF) || errors.Is(err, as.ErrReplayMismatch) {
					t.Fatal(msg, err)
				}
				if tc.name != "read" || mode == as.ModeRecord {
					requireError(t, err, tc.want)
				}
				_, err = reader.Recv()
				requireError(t, err, io.EOF)
				reader.Close()
				finish(t, scope, run)
			}
		})
	}
}

func TestStreamCloseRace(t *testing.T) {
	for _, terminal := range []error{nil, io.ErrUnexpectedEOF} {
		for range 12 {
			scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
			r, w := schema.Pipe[*schema.Message](1)
			adapter, err := NewChatModel(streamFunc(func(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
				return r, nil
			}), Config{})
			must(t, err)
			reader, err := adapter.Stream(callContext(t.Context(), run, "race"), nil)
			must(t, err)
			var wg sync.WaitGroup
			wg.Go(func() {
				msg, err := reader.Recv()
				if err == nil {
					if _, ok := ModelCallRefFromMessage(msg); !ok || terminal != nil {
						t.Error("unexpected successful reference")
					}
				} else if !errors.Is(err, as.ErrModelStreamClosed) && !errors.Is(err, terminal) {
					t.Error(err)
				}
			})
			wg.Go(reader.Close)
			if terminal != nil {
				w.Send(nil, terminal)
			}
			w.Close()
			wg.Wait()
			reader.Close()
			finishAfterClose(t, scope, run)
		}
	}
}
