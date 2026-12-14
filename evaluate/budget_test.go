// Tests zero and inclusive budgets, coverage gaps, failed or pending calls and invalid token sums.
package evaluate

import (
	"errors"
	"math"
	"strconv"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
)

func TestBudgetEvidence(t *testing.T) {
	set := compile(t, Rule{ID: "zero", Type: BudgetModelCalls, Max: new(int64(0))},
		Rule{ID: "two", Type: BudgetModelCalls, Max: new(int64(2))},
		Rule{ID: "none", Type: BudgetTotalTokens, Max: new(int64(0))},
		Rule{ID: "limit", Type: BudgetTotalTokens, Max: new(int64(12))})
	fail, gap := AssertionFailed, InsufficientEvidence
	zero := check(t, sample(t, "snapshot-v1"), set, "", "", gap, gap)
	if zero.Results[2].Observation.Tokens.Status != inspect.TokenUsageUnavailable {
		t.Fatal("expected unavailable")
	}
	tr := sample(t, "diff-baseline")
	tr.Steps[3].ModelOutput.Usage = &agentscope.Usage{PromptTokens: 5}
	check(t, tr, set, fail, "", fail, "")
	tr.Steps[0].ModelOutput.Usage = &agentscope.Usage{}
	check(t, tr, set, fail, "", "", "")
	tr.Steps[3].ModelOutput = nil
	tr.Steps[3].Error = &recording.RecordedError{Kind: agentscope.ErrorKindTimeout, Message: "model failed"}
	tr.Steps[0].ModelOutput.Usage = nil
	result := check(t, tr, set, fail, "", gap, gap)
	if len(result.Results[3].Issues) != 2 || len(result.Results[3].Observation.MissingUsage) != 2 {
		t.Fatal("missing usage positions")
	}
	tr = sample(t, "diff-candidate")
	tr.Steps[2] = inspect.Step{Kind: inspect.ModelStep, StartedSequence: 6, CallID: "pending", StartedAt: tr.Steps[2].StartedAt, ModelInput: tr.Steps[0].ModelInput}
	result = check(t, tr, set, fail, gap, fail, gap)
	issues := result.Results[3].Issues
	if len(issues) != 2 || issues[0].Location.StartedSequence != 6 || issues[1].Location.StepIndex != nil || result.Results[1].Observation.Observed != 2 {
		t.Fatal("missing usage and tail must be separate")
	}
}

func TestInvalidUsage(t *testing.T) {
	set := compile(t, Rule{ID: "budget", Type: BudgetTotalTokens, Max: new(int64(math.MaxInt64))})
	for _, usage := range []agentscope.Usage{{PromptTokens: -1}, {CompletionTokens: -1}, {TotalTokens: -1}, {PromptTokens: math.MaxInt}, {CompletionTokens: math.MaxInt}, {TotalTokens: math.MaxInt}} {
		tr := sample(t, "diff-baseline")
		tr.Steps[0].ModelOutput.Usage = &agentscope.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
		tr.Steps[3].ModelOutput.Usage = &usage
		if strconv.IntSize == 32 && usage.PromptTokens >= 0 && usage.CompletionTokens >= 0 && usage.TotalTokens >= 0 {
			continue
		}
		if result, err := Evaluate(tr, set); !errors.Is(err, ErrInvalidTrace) || len(result.Results) != 0 {
			t.Fatalf("usage %+v: %v", usage, err)
		}
	}
}
