// Package telemetry owns optional process instrumentation for Runtime and Worker.
package telemetry

import (
	"context"
	"log/slog"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
)

// Configure is called by the two binaries only. Embedders supply their own globals.
func Configure(ctx context.Context, name string) func() {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" || os.Getenv("OTEL_SDK_DISABLED") == "true" {
		return func() {}
	}
	res := resource.NewSchemaless(attribute.String("service.name", name))
	traces, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(2*time.Second))
	if err != nil {
		slog.Warn("trace exporter unavailable")
		return func() {}
	}
	tp := trace.NewTracerProvider(trace.WithResource(res), trace.WithBatcher(traces, trace.WithBatchTimeout(time.Second)))
	otel.SetTracerProvider(tp)
	metrics, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithTimeout(2*time.Second))
	var mp *metric.MeterProvider
	if err == nil {
		mp = metric.NewMeterProvider(metric.WithResource(res), metric.WithReader(metric.NewPeriodicReader(metrics, metric.WithInterval(5*time.Second))))
		otel.SetMeterProvider(mp)
	} else {
		slog.Warn("metric exporter unavailable")
	}
	return func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := tp.Shutdown(shutdown); err != nil {
			slog.Warn("trace flush failed")
		}
		if mp != nil {
			if err := mp.Shutdown(shutdown); err != nil {
				slog.Warn("metric flush failed")
			}
		}
	}
}
