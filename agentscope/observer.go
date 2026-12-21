package agentscope

import (
	"context"
	"errors"
	"time"
)

// Observer receives scalar lifecycle facts only. Implementations must be
// concurrency-safe, return promptly and never reenter the observed Run.
type Observer interface {
	StartRun(context.Context, RunInfo) RunObservation
}

type RunObservation interface {
	// StartCall may overlay tracing values on ctx. Preserve deadlines and cancellation.
	StartCall(context.Context, CallInfo) (context.Context, CallObservation)
	// Reject may race End or follow it when an operation loses the Finish race.
	Reject(RejectInfo)
	End(RunSummary)
}

type CallObservation interface{ End(CallSummary) }

type RunInfo struct {
	RunID     string
	Mode      Mode
	StartedAt time.Time
}

type CallKind string

const (
	CallModel CallKind = "model"
	CallTool  CallKind = "tool"
)

type CallInfo struct {
	CallID, SourceCallID string
	Kind                 CallKind
	Stream               bool
	StartedAt            time.Time
}

type RejectReason string

const (
	RejectMismatch   RejectReason = "mismatch"
	RejectDuplicate  RejectReason = "duplicate"
	RejectIncomplete RejectReason = "incomplete"
	RejectInvalid    RejectReason = "invalid"
	RejectNotOpen    RejectReason = "not_open"
)

type RejectInfo struct {
	Kind   CallKind
	Reason RejectReason
}

type CallOutcome string

const (
	CallSucceeded     CallOutcome = "succeeded"
	CallBusinessError CallOutcome = "business_error"
	CallCancelled     CallOutcome = "cancelled"
	CallClosed        CallOutcome = "closed"
	CallTimeout       CallOutcome = "timeout"
	CallFailed        CallOutcome = "failed"
)

// RecordingFailures counts failed logical writes, not confirmation attempts.
type RecordingFailures struct{ Started, Chunk, Finished uint64 }

type CallSummary struct {
	EndedAt, FirstChunkAt time.Time
	DeliveredChunks       uint64
	Usage                 *Usage
	Outcome               CallOutcome
	FailureStage          FailureStage
	RecordingFailures     RecordingFailures
	CleanupFailed         bool
}

type RunSummary struct {
	EndedAt time.Time
	// Status is empty when StartRun failed.
	Status          RunStatus
	FailureStage    FailureStage
	FailureKind     ErrorKind
	RecordingFailed bool // False for writes blocked by an earlier unconfirmed commit.
}

type callObservation struct {
	handle  CallObservation
	summary CallSummary
}

func observe(fn func()) {
	defer func() { _ = recover() }()
	fn()
}

func (r *Run) observeStart(ctx context.Context, o Observer) {
	if o == nil {
		return
	}
	observe(func() { r.observation = o.StartRun(ctx, RunInfo{r.id, r.mode, time.Now()}) })
}

func (r *Run) observeEnd(status RunStatus, stage FailureStage, err error) {
	if r.observation == nil {
		return
	}
	result := RunSummary{EndedAt: time.Now(), Status: status}
	if err != nil {
		result.FailureStage = stage
		result.FailureKind = ErrorKindRecording
		result.RecordingFailed = failedWrite(err, stage, "")
		if stage == FailureStageReplayLookup {
			result.FailureKind = ErrorKindUnknown
		}
	}
	observe(func() { r.observation.End(result) })
}

func (r *Run) reject(kind CallKind, reason RejectReason) {
	if r.observation != nil {
		observe(func() { r.observation.Reject(RejectInfo{kind, reason}) })
	}
}

func (op *operation) observeStart(info CallInfo) {
	if op.run.observation == nil {
		return
	}
	info.CallID = op.id
	info.StartedAt = time.Now()
	observe(func() {
		ctx, h := op.run.observation.StartCall(op.ctx, info)
		if !missing(h) {
			op.observation = &callObservation{handle: h, summary: CallSummary{Outcome: CallSucceeded}}
			if !missing(ctx) {
				op.ctx = ctx
			}
		}
	})
}

// A blocked committer returns the original SDKError for all later calls.
func failedWrite(err error, stage FailureStage, id string) bool {
	e, ok := err.(*SDKError)
	return ok && e.Stage == stage && e.CallID == id
}

func (op *operation) observeFailure(err error, stage FailureStage) {
	if op.observation == nil || err == nil {
		return
	}
	s := &op.observation.summary
	s.FailureStage = stage
	switch {
	case s.RecordingFailures != (RecordingFailures{}), errors.Is(err, ErrRecording):
		s.Outcome = CallFailed
	case errors.Is(err, ErrModelStreamClosed):
		s.Outcome = CallClosed
	case errors.Is(err, context.DeadlineExceeded):
		s.Outcome = CallTimeout
	case errors.Is(err, context.Canceled):
		s.Outcome = CallCancelled
	default:
		s.Outcome = CallFailed
	}
}

func (o *callObservation) end() {
	if o != nil {
		observe(func() { o.handle.End(o.summary) })
	}
}
