package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"go.opentelemetry.io/otel/trace"
)

var (
	errDeadline = errors.New("task deadline")
	errTimeout  = errors.New("attempt timeout")
)

func (w worker) submit(parent context.Context, path string, action d.Action, body d.Submission) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 12*time.Second)
	defer cancel()
	for {
		status, err := w.post(ctx, path+string(action), "", body, nil)
		if err == nil || status >= 400 && status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (w worker) execute(parent context.Context, a d.Assignment) {
	l := a.Lease
	var links []trace.Link
	for _, v := range a.Links {
		if link, ok := telemetry.Link(v.Parent, v.State); ok {
			links = append(links, link)
		}
	}
	parent, span := telemetry.Tracer().Start(parent, "agentscope.attempt", trace.WithNewRoot(), trace.WithLinks(links...))
	defer span.End()
	telemetry.Attr(parent, "task.id", l.TaskID)
	telemetry.Attr(parent, "attempt.id", l.AttemptID)
	telemetry.Attr(parent, "worker.id", l.WorkerID)
	telemetry.Attr(parent, "agent.type", a.Task.AgentType)
	telemetry.Attr(parent, "agent.version", a.Task.AgentVersion)
	telemetry.Active(parent, "worker.executing", 1)
	defer telemetry.Active(parent, "worker.executing", -1)
	defer telemetry.Duration(parent, "attempt.duration", time.Now())
	path := "attempts/" + l.AttemptID + "/"
	v := d.Submission{FencingToken: l.FencingToken}
	started := time.Now()
	var lease d.Lease
	if _, err := w.post(parent, path+"start", "", v, &lease); err != nil {
		if !errors.Is(err, d.ErrLeaseLost) {
			w.submit(parent, path, d.Release, v)
		}
		return
	}
	policy := a.Task.Policy
	deadline := started.Add(time.Duration(policy.TimeoutSeconds) * time.Second)
	cause := errTimeout
	if policy.Deadline != nil && !policy.Deadline.After(deadline) {
		deadline, cause = *policy.Deadline, errDeadline
	}
	timed, stop := context.WithDeadlineCause(parent, deadline, cause)
	defer stop()
	ctx, cancel := context.WithCancelCause(timed)
	defer cancel(nil)
	renew, end := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-renew.Done():
				return
			case <-ticker.C:
				_, err := w.post(renew, path+"renew", "", d.Submission{FencingToken: l.FencingToken}, nil)
				if err != nil {
					if renew.Err() == nil {
						if errors.Is(err, d.ErrTaskStateConflict) {
							cancel(err)
						} else {
							cancel(d.ErrLeaseLost)
						}
					}
					return
				}
			}
		}
	}()
	// Join renewal before submission so an in-flight response cannot race a terminal write.
	defer func() { end(); <-done }()
	observer := new(telemetry.SDKObserver)
	scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeRecord, Recorder: w.recorder}, observer)
	if err != nil {
		w.reportFailure(parent, path, v, "recording_unavailable")
		return
	}
	defer scope.Close()
	metadata := map[string]json.RawMessage{}
	for k, value := range map[string]string{"task_id": l.TaskID, "attempt_id": l.AttemptID, "worker_id": l.WorkerID} {
		metadata[k], _ = json.Marshal(value)
	}
	if lease.ResumeCheckpointID != "" {
		telemetry.Attr(parent, "checkpoint.id", lease.ResumeCheckpointID)
		metadata["resume_checkpoint_id"], _ = json.Marshal(lease.ResumeCheckpointID)
	}
	def := a.Task.Definition
	// The worker's effective empty configuration is an explicit JSON object.
	config := def.Config
	if config == nil {
		config = json.RawMessage("{}")
	}
	run, err := scope.StartRun(ctx, as.RunOptions{Metadata: metadata, AgentType: def.AgentType, AgentVersion: def.AgentVersion, Config: config, Input: as.JSONEvidence(def.Input)})
	if err != nil {
		w.reportFailure(parent, path, v, "recording_unavailable")
		return
	}
	v.RunID = run.ID()
	if err = w.submit(parent, path, d.BindRun, v); err != nil {
		run.Finish(ctx, as.RunOutcome{Status: as.RunStatusCancelled})
		if !errors.Is(err, d.ErrLeaseLost) {
			w.submit(parent, path, d.Release, d.Submission{FencingToken: l.FencingToken})
		}
		return
	}

	recovery := &recovery{worker: w, path: path, token: l.FencingToken, source: lease.ResumeCheckpointID, target: AgentKey{def.AgentType, def.AgentVersion, def.SchemaVersion}}
	result := w.invoke(observer.Context(ctx), def, &Execution{run: run, recovery: recovery})
	end()
	<-done
	why := context.Cause(ctx)
	action := d.Complete
	outcome := as.RunOutcome{Status: as.RunStatusSucceeded}
	switch why {
	case d.ErrLeaseLost, d.ErrTaskStateConflict, context.Canceled:
		action = d.ConfirmCancel
		outcome.Status = as.RunStatusCancelled
	case errTimeout:
		result.err = &AgentError{Code: "attempt_timeout", Message: "attempt timed out", Retryable: true}
	case errDeadline:
		result.err = &AgentError{Code: "task_deadline_exceeded", Message: "task deadline exceeded"}
	}
	if action == d.Complete && result.err != nil {
		action = d.Fail
		v.Failure = classify(result.err)
		outcome = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Kind: "agent", Code: v.Failure.Code, Message: v.Failure.Message}}
	}
	telemetry.Attr(parent, "attempt.outcome", string(outcome.Status))
	if outcome.Status != as.RunStatusSucceeded {
		telemetry.Failed(parent)
	}
	if action == d.Complete {
		outcome.Output = as.JSONEvidence(result.output)
	}
	finishErr := run.Finish(ctx, outcome)
	switch why {
	case d.ErrLeaseLost, errDeadline:
		return
	case context.Canceled:
		w.submit(parent, path, d.Release, d.Submission{FencingToken: l.FencingToken})
		return
	}
	if finishErr != nil {
		log.Printf("attempt %s: SDK run finalization failed", l.AttemptID)
	}
	if finishErr != nil && action == d.Complete {
		w.reportFailure(parent, path, v, "recording_failed")
		return
	}
	if action == d.Complete {
		v.Result = result.output
	}
	if err = w.submit(parent, path, action, v); err != nil {
		log.Printf("attempt %s submission: %v", l.AttemptID, err)
	}
}

func (w worker) reportFailure(parent context.Context, path string, v d.Submission, code string) {
	v.Failure = &d.Failure{Code: code, Message: "SDK recording failed", Retryable: true}
	if err := w.submit(parent, path, d.Fail, v); err != nil {
		log.Print(err)
	}
}

type response struct {
	output json.RawMessage
	err    error
}

func (w worker) invoke(ctx context.Context, def d.Definition, e *Execution) response {
	done := make(chan response, 1)
	go func() {
		var r response
		defer func() {
			if recover() != nil {
				r = response{err: &AgentError{Code: "agent_panic", Message: "agent panicked"}}
			}
			done <- r
		}()
		factory, err := w.registry.Resolve(AgentKey{def.AgentType, def.AgentVersion, def.SchemaVersion})
		if err != nil {
			r.err = &AgentError{Code: "unsupported_agent", Message: "agent not registered"}
			return
		}
		if ctx.Err() != nil {
			return
		}
		if c := e.recovery; c.source != "" {
			c.snapshot, err = c.load(ctx, c.source)
			if err != nil {
				r.err = err
				return
			}
		}
		agent, err := factory.New(ctx, def.Config)
		if err != nil {
			r.err = err
			return
		}
		if ctx.Err() != nil {
			return
		}
		r.output, r.err = agent.Execute(ctx, def.Input, e)
		if r.err == nil {
			if raw, ok := d.NormalizeResult(r.output); ok {
				r.output = raw
				return
			}
			r.err = &AgentError{Code: "invalid_result", Message: "invalid or oversized JSON result"}
		}
	}()
	select {
	case r := <-done:
		return r
	case <-ctx.Done():
		select {
		case r := <-done:
			return r
		case <-time.After(2 * time.Second):
			return response{err: ctx.Err()}
		}
	}
}

func classify(err error) *d.Failure {
	var ae *AgentError
	if errors.As(err, &ae) && ae != nil && valid(ae.Code, 64) && valid(ae.Message, 1024) {
		return &d.Failure{Code: ae.Code, Message: ae.Message, Retryable: ae.Retryable}
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return &d.Failure{Code: "network_timeout", Message: "network timeout", Retryable: true}
	}
	return &d.Failure{Code: "agent_failed", Message: "agent execution failed"}
}
