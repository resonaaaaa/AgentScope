package agentscope

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

type probe struct {
	panicAt  string
	calls    []CallSummary
	runs     []RunSummary
	rejected []RejectInfo
	hook     func(CallSummary)
}
type probeCall struct{ p *probe }

func (p *probe) check(name string) {
	if p.panicAt == name {
		panic(name)
	}
}
func (p *probe) StartRun(context.Context, RunInfo) RunObservation { p.check("run"); return p }
func (p *probe) StartCall(ctx context.Context, _ CallInfo) (context.Context, CallObservation) {
	p.check("call")
	return ctx, probeCall{p}
}
func (p *probe) End(s RunSummary)    { p.check("finish"); p.runs = append(p.runs, s) }
func (p *probe) Reject(i RejectInfo) { p.check("reject"); p.rejected = append(p.rejected, i) }
func (c probeCall) End(s CallSummary) {
	c.p.check("end")
	if c.p.hook != nil {
		c.p.hook(s)
		return
	}
	c.p.calls = append(c.p.calls, s)
}

func TestObservationCommitBoundaries(t *testing.T) {
	for _, tc := range []struct {
		kind             string
		unknown, confirm bool
	}{
		{EventRunStarted, false, false}, {EventModelCallStarted, false, false}, {EventModelCallFinished, false, false}, {EventRunFinished, false, false},
		{EventModelCallStarted, true, true}, {EventModelCallFinished, true, false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := t.Context()
			var attempts, exec int
			p := new(probe)
			scope, err := NewScopeWithObserver(ScopeConfig{Mode: ModeRecord, Recorder: testWriter(func(_ context.Context, e ExecutionEvent) error {
				if e.Kind != tc.kind {
					return nil
				}
				attempts++
				if tc.unknown {
					if tc.confirm && attempts == 2 {
						return nil
					}
					return ErrCommitUnknown
				}
				return io.ErrShortWrite
			})}, p)
			requireKind(t, err, nil)
			r, err := scope.StartRun(ctx, RunOptions{})
			if tc.kind == EventRunStarted {
				requireKind(t, err, ErrRecording)
			} else {
				requireKind(t, err, nil)
				_, _, err = r.ModelCall(ctx, ModelRequest{}, ModelExecutorFunc(func(context.Context, ModelRequest) (ModelResponse, error) { exec++; return ModelResponse{}, nil }), ModelCallOptions{"x"})
				started := tc.kind == EventModelCallStarted && !tc.confirm
				finished := tc.kind == EventModelCallFinished
				if started || finished {
					requireKind(t, err, ErrRecording)
				} else {
					requireKind(t, err, nil)
				}
				if (exec == 0) != started || len(p.calls) != 1 {
					t.Fatalf("exec %d summaries %+v", exec, p.calls)
				}
				want := RecordingFailures{}
				if started {
					want.Started = 1
				}
				if finished {
					want.Finished = 1
				}
				if got := p.calls[0]; got.RecordingFailures != want || (got.Outcome == CallFailed) != (started || finished) || got.EndedAt.IsZero() {
					t.Fatal(got)
				}
				requireKind(t, r.Finish(ctx, RunOutcome{}), ErrInvalidConfig)
				if len(p.runs) != 0 {
					t.Fatal("early end")
				}
				err = r.Finish(ctx, success)
				if tc.kind == EventRunFinished || tc.unknown && !tc.confirm {
					requireKind(t, err, ErrRecording)
				} else {
					requireKind(t, err, nil)
				}
				requireKind(t, r.Finish(ctx, success), ErrRunNotOpen)
			}
			requireKind(t, scope.Close(), nil)
			if len(p.runs) != 1 || p.runs[0].RecordingFailed != (tc.kind == EventRunStarted || tc.kind == EventRunFinished) || (p.runs[0].Status == "") != (tc.kind == EventRunStarted) || (attempts == 2) != tc.unknown {
				t.Fatal(p.runs, attempts)
			}
		})
	}
}

func TestObservationParityAndPanic(t *testing.T) {
	ctx := t.Context()
	run := func(observer Observer) eventSource {
		var events eventSource
		cfg := ScopeConfig{Mode: ModeRecord, Recorder: testWriter(func(_ context.Context, e ExecutionEvent) error { events = append(events, e); return nil })}
		s, err := NewScope(cfg)
		if observer != nil {
			s, err = NewScopeWithObserver(cfg, observer)
		}
		requireKind(t, err, nil)
		r, err := s.StartRun(ctx, RunOptions{})
		requireKind(t, err, nil)
		executor := ModelExecutorFunc(func(context.Context, ModelRequest) (ModelResponse, error) {
			return ModelResponse{Usage: &Usage{PromptTokens: 3}}, nil
		})
		opts := ModelCallOptions{"key"}
		resp, _, err := r.ModelCall(ctx, ModelRequest{}, executor, opts)
		requireKind(t, err, nil)
		if resp.Usage.PromptTokens != 3 {
			t.Fatal("mutated result")
		}
		_, _, err = r.ModelCall(ctx, ModelRequest{}, executor, opts)
		requireKind(t, err, ErrModelInvocationAlreadyUsed)
		requireKind(t, r.Finish(ctx, success), nil)
		requireKind(t, s.Close(), nil)
		replay, err := NewScopeWithObserver(ScopeConfig{Mode: ModeReplay, SnapshotReader: events}, observer)
		requireKind(t, err, nil)
		rr, err := replay.StartRun(ctx, RunOptions{ReplaySourceRunID: r.ID()})
		requireKind(t, err, nil)
		_, _, err = rr.ModelCall(ctx, ModelRequest{Model: "different"}, nil, opts)
		requireKind(t, err, ErrReplayMismatch)
		got, _, err := rr.ModelCall(ctx, ModelRequest{}, nil, opts)
		requireKind(t, err, nil)
		if !reflect.DeepEqual(resp, got) {
			t.Fatal("replay changed")
		}
		_, _, err = rr.ModelCall(ctx, ModelRequest{}, nil, opts)
		requireKind(t, err, ErrReplayAlreadyConsumed)
		requireKind(t, rr.Finish(ctx, success), nil)
		requireKind(t, replay.Close(), nil)
		for i := range events {
			e := &events[i]
			e.RunID = ""
			e.CallID = ""
			e.EventID = ""
			e.At = time.Time{}
		}
		return events
	}
	baseline := run(nil)
	for _, where := range []string{"", "run", "call", "end", "reject", "finish"} {
		p := &probe{panicAt: where, hook: func(s CallSummary) { s.Usage.PromptTokens = 99 }}
		if got := run(p); !reflect.DeepEqual(got, baseline) {
			t.Errorf("observer changed events at %q", where)
		}
		if where == "" && !reflect.DeepEqual(p.rejected, []RejectInfo{{CallModel, RejectDuplicate}, {CallModel, RejectMismatch}, {CallModel, RejectDuplicate}}) {
			t.Fatal(p.rejected)
		}
	}
}

func TestObserverStreamReleaseBeforeNotification(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var count atomic.Int32
		p := &probe{hook: func(s CallSummary) {
			if count.Add(1) == 1 {
				close(entered)
				<-release
				close(done)
			}
		}}
		scope, err := NewScopeWithObserver(ScopeConfig{Mode: ModeLive}, p)
		requireKind(t, err, nil)
		r, err := scope.StartRun(t.Context(), RunOptions{})
		requireKind(t, err, nil)
		src := &blockedStream{entered: make(chan struct{}), done: make(chan struct{})}
		stream, _, err := r.StreamModelCall(ctx, ModelRequest{}, StreamingModelFunc(func(context.Context, ModelRequest) (ModelStream, error) { return src, nil }), ModelCallOptions{})
		requireKind(t, err, nil)
		read := make(chan error, 1)
		go func() { _, err := stream.Recv(); read <- err }()
		<-src.entered
		requireKind(t, r.Finish(ctx, success), ErrRunHasActiveOperations)
		cause := ErrModelStreamClosed
		if cancelled {
			cause = context.Canceled
			cancel()
		} else {
			go stream.Close()
		}
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("missing End")
		}
		check := make(chan error, 1)
		go func() {
			_, err := stream.Result()
			if !errors.Is(err, cause) {
				check <- errors.New("terminal result not published")
				return
			}
			check <- errors.Join(stream.Close(), r.Finish(ctx, success), scope.Close())
		}()
		select {
		case err := <-check:
			requireKind(t, err, nil)
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("observer holds lifecycle or stream lock")
		}
		close(release)
		<-done
		requireKind(t, <-read, cause)
		cancel()
		if count.Load() != 1 || len(p.runs) != 1 {
			t.Fatal("unbalanced notifications")
		}
	}
}

func TestObserverContendedStreamEnd(t *testing.T) {
	for _, fail := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		entered, resume := make(chan struct{}), make(chan struct{})
		var ends atomic.Int32
		summary := make(chan CallSummary, 1)
		p := &probe{hook: func(v CallSummary) {
			if ends.Add(1) == 1 {
				summary <- v
			}
		}}
		scope, err := NewScopeWithObserver(ScopeConfig{Mode: ModeRecord, Recorder: testWriter(func(_ context.Context, e ExecutionEvent) error {
			if e.Kind == EventModelStreamChunk {
				close(entered)
				<-resume
				if fail {
					return io.ErrShortWrite
				}
			}
			return nil
		})}, p)
		requireKind(t, err, nil)
		r, err := scope.StartRun(t.Context(), RunOptions{})
		requireKind(t, err, nil)
		st, _, err := r.StreamModelCall(ctx, ModelRequest{}, StreamingModelFunc(func(context.Context, ModelRequest) (ModelStream, error) { return endlessStream{}, nil }), ModelCallOptions{"stream"})
		requireKind(t, err, nil)
		read, closed := make(chan error, 1), make(chan error, 1)
		go func() { _, err := st.Recv(); read <- err }()
		<-entered
		go func() { closed <- st.Close() }()
		cancel()
		close(resume)
		err = <-read
		if fail {
			requireKind(t, err, ErrRecording)
		} else {
			requireKind(t, err, nil)
		}
		requireKind(t, <-closed, nil)
		requireKind(t, st.Close(), nil)
		var result CallSummary
		select {
		case result = <-summary:
		case <-time.After(3 * time.Second):
			t.Fatal("missing summary")
		}
		if fail {
			if result.DeliveredChunks != 0 || result.RecordingFailures.Chunk != 1 || result.Outcome != CallFailed {
				t.Fatal(result)
			}
		} else if result.DeliveredChunks != 1 || result.FirstChunkAt.IsZero() || result.Outcome != CallCancelled && result.Outcome != CallClosed {
			t.Fatal(result)
		}
		requireKind(t, r.Finish(ctx, success), nil)
		requireKind(t, scope.Close(), nil)
		if ends.Load() != 1 {
			t.Fatal("duplicate terminal summary")
		}
	}
}
