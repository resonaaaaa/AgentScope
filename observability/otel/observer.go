// Package asotel observes SDK lifecycles using application-owned OpenTelemetry
// providers. It installs no globals and never exports application payloads.
package asotel

import (
	"context"
	"errors"
	"sync"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

const instrumentation = "github.com/resonaaaaa/AgentScope/observability/otel"

type Config struct {
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
}

type observer struct {
	tracer  trace.Tracer
	metrics instruments
}

// New requires at least one provider. Shutdown and flushing belong to the caller.
func New(cfg Config) (as.Observer, error) {
	if cfg.TracerProvider == nil && cfg.MeterProvider == nil {
		return nil, errors.New("asotel: provide a tracer or meter provider")
	}
	var tracer trace.Tracer
	if cfg.TracerProvider != nil {
		tracer = cfg.TracerProvider.Tracer(instrumentation)
	}
	if cfg.MeterProvider == nil {
		cfg.MeterProvider = metricnoop.NewMeterProvider()
	}
	m, err := newInstruments(cfg.MeterProvider.Meter(instrumentation))
	if err != nil {
		return nil, err
	}
	return &observer{tracer: tracer, metrics: m}, nil
}

type run struct {
	*observer
	info   as.RunInfo
	span   trace.Span
	parent trace.SpanContext
	mu     sync.Mutex
	models map[string]trace.SpanContext
}

type call struct {
	info    as.CallInfo
	span    trace.Span
	mode    as.Mode
	metrics *instruments
}

func (o *observer) StartRun(ctx context.Context, i as.RunInfo) as.RunObservation {
	if o.tracer == nil {
		return &run{observer: o, info: i, span: tracenoop.Span{}}
	}
	_, span := o.tracer.Start(ctx, "agentscope.run", trace.WithTimestamp(i.StartedAt), trace.WithAttributes(
		attribute.String("agentscope.run.id", i.RunID), modeAttr(i.Mode)))
	return &run{observer: o, info: i, span: span, parent: span.SpanContext(), models: make(map[string]trace.SpanContext)}
}

func (r *run) StartCall(ctx context.Context, i as.CallInfo) (context.Context, as.CallObservation) {
	if r.tracer == nil {
		return ctx, &call{i, tracenoop.Span{}, r.info.Mode, &r.metrics}
	}
	opts := []trace.SpanStartOption{trace.WithTimestamp(i.StartedAt), trace.WithAttributes(
		attribute.String("agentscope.run.id", r.info.RunID), attribute.String("agentscope.call.id", i.CallID),
		modeAttr(r.info.Mode), kindAttr(i.Kind), streamAttr(i.Stream))}
	name := "agentscope.model"
	if i.Kind == as.CallTool {
		name = "agentscope.tool"
	}
	if i.SourceCallID != "" {
		r.mu.Lock()
		parent := r.models[i.SourceCallID]
		r.mu.Unlock()
		if parent.IsValid() {
			opts = append(opts, trace.WithLinks(trace.Link{SpanContext: parent}))
		}
	}
	ctx = trace.ContextWithSpanContext(ctx, r.parent)
	child, span := r.tracer.Start(ctx, name, opts...)
	if i.Kind == as.CallModel {
		sc := span.SpanContext()
		r.mu.Lock()
		if r.models != nil {
			r.models[i.CallID] = sc
		}
		r.mu.Unlock()
	}
	return child, &call{i, span, r.info.Mode, &r.metrics}
}

func (r *run) Reject(i as.RejectInfo) {
	r.metrics.rejections.Add(context.Background(), 1, metric.WithAttributes(modeAttr(r.info.Mode), kindAttr(i.Kind), attribute.String("agentscope.reason", string(i.Reason))))
}

func (r *run) End(s as.RunSummary) {
	// A directly deferred Span.End can turn a metrics panic into a raw exception event.
	defer func() { r.span.End(trace.WithTimestamp(s.EndedAt)) }()
	r.mu.Lock()
	r.models = nil
	r.mu.Unlock()
	outcome := string(s.Status)
	if outcome == "" {
		outcome = "start_failed"
	}
	commit := "not_applicable"
	if r.info.Mode == as.ModeRecord {
		commit = "succeeded"
		if s.FailureStage != "" {
			commit = "failed"
			if s.RecordingFailed {
				r.metrics.recordFailure(r.info.Mode, s.FailureStage, 1)
			}
		}
	}
	r.span.SetAttributes(outcomeAttr(outcome), attribute.String("agentscope.recording", commit))
	if s.FailureStage != "" {
		r.span.SetAttributes(stageAttr(s.FailureStage), attribute.String("agentscope.failure.kind", string(s.FailureKind)))
		r.span.SetStatus(codes.Error, string(s.FailureStage))
	} else if s.Status == as.RunStatusFailed {
		r.span.SetStatus(codes.Error, "failed")
	}
	r.metrics.run.Record(metricContext(r.parent), s.EndedAt.Sub(r.info.StartedAt).Seconds(), metric.WithAttributes(modeAttr(r.info.Mode), outcomeAttr(outcome)))
}

func (c *call) End(s as.CallSummary) {
	defer func() { c.span.End(trace.WithTimestamp(s.EndedAt)) }()
	ctx := metricContext(c.span.SpanContext())
	outcome := outcomeAttr(string(s.Outcome))
	c.span.SetAttributes(outcome, attribute.Bool("agentscope.cleanup.failed", s.CleanupFailed))
	if s.FailureStage != "" {
		c.span.SetAttributes(stageAttr(s.FailureStage))
	}
	switch {
	case s.Outcome == as.CallFailed || s.Outcome == as.CallTimeout:
		c.span.SetStatus(codes.Error, string(s.Outcome))
	case s.CleanupFailed:
		c.span.SetStatus(codes.Error, "cleanup_failed")
	}
	c.metrics.duration.Record(ctx, s.EndedAt.Sub(c.info.StartedAt).Seconds(), metric.WithAttributes(modeAttr(c.mode), kindAttr(c.info.Kind), streamAttr(c.info.Stream), outcome))
	f := s.RecordingFailures
	for _, v := range []struct {
		stage as.FailureStage
		count uint64
	}{
		{as.FailureStageStartedRecording, f.Started}, {as.FailureStageChunkRecording, f.Chunk}, {as.FailureStageFinishedRecording, f.Finished},
	} {
		if v.count > 0 {
			c.span.SetAttributes(attribute.Int64("agentscope.recording.failures."+string(v.stage), int64(v.count)))
			c.metrics.recordFailure(c.mode, v.stage, int64(v.count))
		}
	}
	if c.info.Kind != as.CallModel {
		return
	}
	if c.info.Stream {
		n := int64(s.DeliveredChunks)
		c.span.SetAttributes(attribute.Int64("agentscope.model.chunks", n))
		c.metrics.chunks.Record(ctx, n, metric.WithAttributes(modeAttr(c.mode)))
		if !s.FirstChunkAt.IsZero() {
			seconds := s.FirstChunkAt.Sub(c.info.StartedAt).Seconds()
			c.span.SetAttributes(attribute.Float64("agentscope.model.first_chunk.duration", seconds))
			c.metrics.first.Record(ctx, seconds, metric.WithAttributes(modeAttr(c.mode)))
		}
	}
	if s.Usage != nil && s.Outcome == as.CallSucceeded && c.mode != as.ModeReplay {
		c.metrics.tokensFor(ctx, c.mode, "prompt", s.Usage.PromptTokens)
		c.metrics.tokensFor(ctx, c.mode, "completion", s.Usage.CompletionTokens)
	}
}
