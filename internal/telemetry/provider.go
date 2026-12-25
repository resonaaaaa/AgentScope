// Package telemetry owns optional process instrumentation for Runtime and Worker.
package telemetry

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
)

var (
	identityOnce  sync.Once
	instanceID    string
	deploymentEnv string
)

func initIdentity() {
	identityOnce.Do(func() {
		id := strings.TrimSpace(os.Getenv("OTEL_SERVICE_INSTANCE_ID"))
		if id == "" || len(id) > 64 {
			id = newInstanceUUID()
		}
		instanceID = id

		env := strings.TrimSpace(os.Getenv("AGENTSCOPE_DEPLOYMENT_ENV"))
		if env == "" {
			env = "development"
		}
		deploymentEnv = env
	})
}

func newInstanceUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// InstanceID returns the process-unique service.instance.id.
func InstanceID() string {
	initIdentity()
	return instanceID
}

// DeploymentEnv returns the deployment environment identifier.
func DeploymentEnv() string {
	initIdentity()
	return deploymentEnv
}

// BuildResource constructs the bounded OTel resource with service.name, service.instance.id, and deployment.environment.name.
func BuildResource(serviceName string) *resource.Resource {
	initIdentity()
	return resource.NewSchemaless(
		attribute.String("service.name", serviceName),
		attribute.String("service.instance.id", instanceID),
		attribute.String("deployment.environment.name", deploymentEnv),
	)
}

// Configure is called by the two binaries only. Embedders supply their own globals.
func Configure(ctx context.Context, name string) func() {
	initIdentity()
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" || os.Getenv("OTEL_SDK_DISABLED") == "true" {
		return func() {}
	}
	res := BuildResource(name)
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
