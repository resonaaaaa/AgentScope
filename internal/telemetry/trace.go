package telemetry

import (
	"context"
	"net/http"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type incoming struct{}

func Tracer() trace.Tracer { return otel.Tracer(scope) }

func Inject(ctx context.Context, h http.Header) {
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(h))
}

func Server(r *http.Request, route string) (*http.Request, trace.Span) {
	ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	ctx = context.WithValue(ctx, incoming{}, trace.SpanContextFromContext(ctx))
	if route == "" {
		route = "unmatched"
	}
	ctx, span := Tracer().Start(ctx, route, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attribute.String("http.route", route)))
	return r.WithContext(ctx), span
}

// Persist only normalized W3C fields. The parent of /start is the worker attempt.
func Fields(ctx context.Context, parent bool) (string, string) {
	if parent {
		if sc, ok := ctx.Value(incoming{}).(trace.SpanContext); ok {
			ctx = trace.ContextWithSpanContext(ctx, sc)
		}
	}
	h := http.Header{}
	Inject(ctx, h)
	state := h.Get("tracestate")
	if len(state) > 512 {
		state = ""
	}
	return h.Get("traceparent"), state
}

func Link(parent, state string) (trace.Link, bool) {
	c := propagation.MapCarrier{"traceparent": parent, "tracestate": state}
	ctx := propagation.TraceContext{}.Extract(context.Background(), c)
	sc := trace.SpanContextFromContext(ctx)
	return trace.Link{SpanContext: sc}, sc.IsValid()
}

func Attr(ctx context.Context, name, value string) {
	if value != "" {
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("agentscope."+name, value))
	}
}

func Failed(ctx context.Context) {
	trace.SpanFromContext(ctx).SetStatus(codes.Error, "operation failed")
}

// SDKObserver is per attempt. It uses the existing SDK observation boundary,
// without coupling the SDK to Runtime or a process-wide provider.
type SDKObserver struct{ span trace.Span }

func (o *SDKObserver) StartRun(ctx context.Context, i as.RunInfo) as.RunObservation {
	Attr(ctx, "run.id", i.RunID)
	_, o.span = Tracer().Start(ctx, "agentscope.run", trace.WithAttributes(attribute.String("agentscope.run.id", i.RunID)))
	return o
}
func (o *SDKObserver) Context(ctx context.Context) context.Context {
	if o.span == nil {
		return ctx
	}
	return trace.ContextWithSpan(ctx, o.span)
}
func (o *SDKObserver) StartCall(ctx context.Context, i as.CallInfo) (context.Context, as.CallObservation) {
	ctx, s := Tracer().Start(o.Context(ctx), "agentscope."+string(i.Kind), trace.WithAttributes(attribute.String("agentscope.call.id", i.CallID)))
	return ctx, callSpan{s}
}
func (o *SDKObserver) Reject(as.RejectInfo) {}
func (o *SDKObserver) End(s as.RunSummary) {
	if s.Status != as.RunStatusSucceeded {
		o.span.SetStatus(codes.Error, string(s.Status))
	}
	o.span.End()
}

type callSpan struct{ span trace.Span }

func (s callSpan) End(c as.CallSummary) {
	if c.Outcome != as.CallSucceeded {
		s.span.SetStatus(codes.Error, string(c.Outcome))
	}
	s.span.End()
}
