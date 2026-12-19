// The example runs synthetic calls offline unless -otlp is explicitly set.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	asotel "github.com/resonaaaaa/AgentScope/observability/otel"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func main() {
	otlp := flag.Bool("otlp", false, "send telemetry to the configured OTLP/HTTP collector")
	flag.Parse()
	if err := example(context.Background(), *otlp); err != nil {
		log.Fatal(err)
	}
}

func example(ctx context.Context, remote bool) (err error) {
	res := resource.NewSchemaless(attribute.String("service.name", "agentscope-example"))
	var processor trace.SpanProcessor
	var reader metric.Reader
	if remote {
		exporter, err := otlptracehttp.New(ctx)
		if err != nil {
			return err
		}
		metrics, err := otlpmetrichttp.New(ctx)
		if err != nil {
			return errors.Join(err, exporter.Shutdown(ctx))
		}
		processor = trace.NewBatchSpanProcessor(exporter, trace.WithMaxQueueSize(512), trace.WithMaxExportBatchSize(128))
		reader = metric.NewPeriodicReader(metrics)
	} else {
		processor = trace.NewSimpleSpanProcessor(tracetest.NewInMemoryExporter())
		reader = metric.NewManualReader()
	}
	tp := trace.NewTracerProvider(trace.WithResource(res), trace.WithSpanProcessor(processor))
	mp := metric.NewMeterProvider(metric.WithResource(res), metric.WithReader(reader))
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = errors.Join(err, tp.ForceFlush(cleanup), mp.ForceFlush(cleanup), tp.Shutdown(cleanup), mp.Shutdown(cleanup))
	}()
	observer, err := asotel.New(asotel.Config{TracerProvider: tp, MeterProvider: mp})
	if err != nil {
		return err
	}
	for _, agent := range []struct {
		name string
		run  exchange
	}{{"native", native}, {"eino", einoExchange}} {
		if err := runModes(ctx, observer, agent.run); err != nil {
			return fmt.Errorf("%s: %w", agent.name, err)
		}
		fmt.Println(agent.name, "live + record + replay OK (replay executions = 0)")
	}
	if !remote {
		var data metricdata.ResourceMetrics
		if err = reader.Collect(ctx, &data); err != nil {
			return err
		}
		for _, scope := range data.ScopeMetrics {
			for _, m := range scope.Metrics {
				fmt.Println(m.Name, m.Unit)
			}
		}
	}
	return nil
}

type exchange func(context.Context, *as.Run, *backend) error

func runModes(ctx context.Context, o as.Observer, agent exchange) error {
	db := memory.New()
	var source string
	for _, mode := range []as.Mode{as.ModeLive, as.ModeRecord, as.ModeReplay} {
		scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: mode, Recorder: db, SnapshotReader: db}, o)
		if err != nil {
			return err
		}
		r, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: source})
		if err != nil {
			return errors.Join(err, scope.Close())
		}
		if mode == as.ModeRecord {
			source = r.ID()
		}
		b := new(backend)
		err = agent(ctx, r, b)
		want := int32(2)
		if mode == as.ModeReplay {
			want = 0
		}
		if b.count.Load() != want {
			err = errors.Join(err, fmt.Errorf("%s: expected %d executions, got %d", mode, want, b.count.Load()))
		}
		outcome := as.RunOutcome{Status: as.RunStatusSucceeded}
		if err != nil {
			outcome = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: "example", Message: "exchange failed"}}
		}
		if err = errors.Join(err, r.Finish(ctx, outcome), scope.Close()); err != nil {
			return err
		}
	}
	return nil
}
