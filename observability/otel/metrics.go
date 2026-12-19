package asotel

import (
	"context"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type instruments struct {
	run, duration, first         metric.Float64Histogram
	chunks                       metric.Int64Histogram
	tokens, failures, rejections metric.Int64Counter
}

func newInstruments(m metric.Meter) (instruments, error) {
	var i instruments
	var err error
	if i.run, err = m.Float64Histogram("agentscope.run.duration", metric.WithUnit("s")); err != nil {
		return i, err
	}
	if i.duration, err = m.Float64Histogram("agentscope.call.duration", metric.WithUnit("s")); err != nil {
		return i, err
	}
	if i.first, err = m.Float64Histogram("agentscope.model.first_chunk.duration", metric.WithUnit("s")); err != nil {
		return i, err
	}
	if i.chunks, err = m.Int64Histogram("agentscope.model.chunks", metric.WithUnit("{chunk}")); err != nil {
		return i, err
	}
	if i.tokens, err = m.Int64Counter("agentscope.model.tokens", metric.WithUnit("{token}")); err != nil {
		return i, err
	}
	if i.failures, err = m.Int64Counter("agentscope.recording.failures", metric.WithUnit("{failure}")); err != nil {
		return i, err
	}
	i.rejections, err = m.Int64Counter("agentscope.call.rejections", metric.WithUnit("{rejection}"))
	return i, err
}

func modeAttr(m as.Mode) attribute.KeyValue { return attribute.String("agentscope.mode", string(m)) }
func kindAttr(k as.CallKind) attribute.KeyValue {
	return attribute.String("agentscope.kind", string(k))
}
func streamAttr(s bool) attribute.KeyValue { return attribute.Bool("agentscope.stream", s) }
func stageAttr(s as.FailureStage) attribute.KeyValue {
	return attribute.String("agentscope.stage", string(s))
}
func outcomeAttr(s string) attribute.KeyValue { return attribute.String("agentscope.outcome", s) }
func metricContext(sc trace.SpanContext) context.Context {
	return trace.ContextWithSpanContext(context.Background(), sc)
}
func (i *instruments) recordFailure(mode as.Mode, stage as.FailureStage, n int64) {
	i.failures.Add(context.Background(), n, metric.WithAttributes(modeAttr(mode), stageAttr(stage)))
}
func (i *instruments) tokensFor(ctx context.Context, mode as.Mode, kind string, n int) {
	if n >= 0 {
		i.tokens.Add(ctx, int64(n), metric.WithAttributes(modeAttr(mode), attribute.String("agentscope.token.type", kind)))
	}
}
