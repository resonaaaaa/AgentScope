package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// TripwireRoundTripper blocks HTTP requests through the guarded client.
type TripwireRoundTripper struct {
	Target string
}

var _ http.RoundTripper = (*TripwireRoundTripper)(nil)

func (t *TripwireRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// RoundTripper owns the request body even when it returns an error.
	if req != nil && req.Body != nil {
		_ = req.Body.Close()
	}
	var target string
	if t != nil {
		target = t.Target
	}
	return nil, tripwireError("HTTP request", target)
}

// TripwireToolExecutor blocks calls at a real tool's entry point.
type TripwireToolExecutor struct {
	Name string
}

var _ agentscope.LegacyToolExecutor = (*TripwireToolExecutor)(nil)

func (t *TripwireToolExecutor) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	var name string
	if t != nil {
		name = t.Name
	}
	return nil, tripwireError("tool call", name)
}

func tripwireError(operation, target string) *ReplayError {
	if target != "" {
		operation += fmt.Sprintf(" to %q", target)
	}
	return &ReplayError{Kind: ErrKindTripwire, Message: operation + " blocked during replay"}
}
