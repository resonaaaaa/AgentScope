package consumer_test

import (
	as "github.com/resonaaaaa/AgentScope/agentscope"
	asotel "github.com/resonaaaaa/AgentScope/observability/otel"
	"go.opentelemetry.io/otel/trace/noop"
	"testing"
)

func TestOptionalObserver(t *testing.T) {
	observer, err := asotel.New(asotel.Config{TracerProvider: noop.NewTracerProvider()})
	if err != nil {
		t.Fatal(err)
	}
	scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeLive}, observer)
	if err != nil {
		t.Fatal(err)
	}
	if err := scope.Close(); err != nil {
		t.Fatal(err)
	}
}
