// Tests the P2 samples, ordered AND evaluation, RuleSet reuse, trace integrity and report safety.
package evaluate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func sample(t *testing.T, name string) inspect.Trace {
	t.Helper()
	dir := "diff"
	if name == "snapshot-v1" {
		dir = "snapshots"
	}
	file, err := os.Open("../testdata/" + dir + "/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	loaded, err := (snapshotfile.Loader{}).Load(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	trace, err := inspect.Build(loaded.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return trace
}

func compile(t *testing.T, rules ...Rule) RuleSet {
	t.Helper()
	set, err := Compile(rules)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func check(t *testing.T, trace inspect.Trace, set RuleSet, want ...Reason) EvalResult {
	t.Helper()
	result, err := Evaluate(trace, set)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != len(want) {
		t.Fatalf("results = %d, want %d", len(result.Results), len(want))
	}
	issues, passed := 0, 0
	for i, r := range result.Results {
		if r.Type != set.rules[i].kind || r.ID != set.rules[i].id {
			t.Fatalf("rule %d out of order", i)
		}
		if r.Passed() {
			passed++
		}
		issues += len(r.Issues)
		if r.Passed() != (want[i] == "") {
			t.Errorf("%s issues = %+v, want %q", r.ID, r.Issues, want[i])
		}
		for _, issue := range r.Issues {
			if issue.Reason != want[i] || issue.Location.Path == "" {
				t.Errorf("%s: %+v, want %q", r.ID, issue, want[i])
			}
		}
	}
	if result.Passed() != (issues == 0) || result.IssueCount() != issues || result.PassedCount() != passed {
		t.Fatal("inconsistent summary")
	}
	return result
}

func TestSampleEvidenceMatrix(t *testing.T) {
	set := compile(t,
		Rule{ID: "success", Type: RunStatus, Expected: json.RawMessage(`"succeeded"`)},
		Rule{ID: "stock", Type: OutputContains, Expected: json.RawMessage(`"Stock"`)},
		Rule{ID: "lookup", Type: ToolRequired, Tool: "lookup"},
		Rule{ID: "no-delete", Type: ToolForbidden, Tool: "delete"},
		Rule{ID: "minimum", Type: ToolCount, Tool: "lookup", Min: new(int64(2))},
		Rule{ID: "maximum", Type: ToolCount, Tool: "lookup", Max: new(int64(2))},
		Rule{ID: "arguments", Type: ToolArguments, Tool: "lookup", Path: new("/id"), Expected: json.RawMessage("1")},
		Rule{ID: "calls", Type: BudgetModelCalls, Max: new(int64(1))},
		Rule{ID: "tokens", Type: BudgetTotalTokens, Max: new(int64(100))},
		Rule{ID: "excess", Type: BudgetTotalTokens, Max: new(int64(10))})
	a, b := sample(t, "diff-baseline"), sample(t, "diff-candidate")
	before, _ := json.Marshal(a)
	fail, gap := AssertionFailed, InsufficientEvidence
	left := check(t, a, set, "", "", "", "", "", "", "", fail, gap, fail)
	right := check(t, b, set, gap, gap, "", gap, "", gap, fail, gap, gap, fail)
	for _, i := range []int{7, 8} {
		at := left.Results[i].Issues[0].Location
		if at.StepIndex == nil || *at.StepIndex != 3 || at.StartedSequence != 8 || at.CallID != "model-2" {
			t.Fatalf("location = %+v", at)
		}
	}
	at := right.Results[6].Issues[0].Location
	if at.StartedSequence != 4 || at.Path != "tool_input/id" || *at.StepIndex != 1 {
		t.Fatalf("argument location = %+v", at)
	}
	tail := right.Results[8].Issues[0].Location
	if tail.StepIndex != nil || tail.Gap == "" || right.Results[8].Observation.Tokens.Status != inspect.TokenUsageComplete ||
		left.Results[8].Observation.Tokens.Status != inspect.TokenUsagePartial {
		t.Fatal("wrong coverage")
	}
	again, err := Evaluate(a, set)
	after, _ := json.Marshal(a)
	if err != nil || !reflect.DeepEqual(left, again) || !bytes.Equal(before, after) {
		t.Fatal("evaluation changed the trace or reused results")
	}
}

func TestInvalidTraceAndZeroRuleSet(t *testing.T) {
	set := compile(t, Rule{ID: "required", Type: ToolRequired, Tool: "lookup"})
	for _, mutate := range []func(*inspect.Trace){
		func(tr *inspect.Trace) { tr.Run.Output = &agentscope.Message{} },
		func(tr *inspect.Trace) {
			tr.Run.Error = &recording.RecordedError{Kind: agentscope.ErrorKindAgent, Message: "agent error"}
		},
		func(tr *inspect.Trace) { tr.Run.LastSequence++ },
		func(tr *inspect.Trace) { tr.Steps[1].CallID = tr.Steps[0].CallID },
		func(tr *inspect.Trace) { tr.Steps[1].Kind = "unknown" },
		func(tr *inspect.Trace) { tr.Steps[1].StartedSequence = 1 },
		func(tr *inspect.Trace) { tr.Steps[1].ToolInput = json.RawMessage(`{"id":1,"id":2}`) },
		func(tr *inspect.Trace) { tr.Steps[2].ToolOutput = json.RawMessage("true") },
		func(tr *inspect.Trace) { tr.Steps[0].FinishedSequence = new(uint64(2)) },
	} {
		tr := sample(t, "diff-candidate")
		mutate(&tr)
		if result, err := Evaluate(tr, set); !errors.Is(err, ErrInvalidTrace) || result.Passed() || len(result.Results) != 0 {
			t.Fatalf("invalid input: %+v %v", result, err)
		}
	}
	if result, err := Evaluate(sample(t, "diff-baseline"), RuleSet{}); !errors.Is(err, ErrInvalidRules) || result.Passed() {
		t.Fatal("empty rule set passed")
	}
}

func TestProtectedLabelsAndBusinessValues(t *testing.T) {
	tr := sample(t, "diff-baseline")
	tr.Run.ID = "user:private-password@tcp(localhost:3306)/db"
	tr.Steps[1].CallID = "sk-fake-credential"
	tr.Steps[1].ToolName = "explicit-secret"
	tr.Run.Output.Content = "actual-business-secret"
	set := compile(t, Rule{ID: strings.Repeat("轨迹", 1000), Type: OutputRegex, Expected: json.RawMessage(`"expected-business-secret"`)},
		Rule{ID: "sk-fake-credential", Type: ToolArguments, Tool: "explicit-secret", Path: new("/explicit-secret"), Expected: json.RawMessage(`"sensitive-value"`)})
	result, err := Evaluate(tr, set, "explicit-secret")
	if err != nil || result.IssueCount() != 2 {
		t.Fatal(err, result)
	}
	id := result.Results[0].ID
	if len(id) > snapshotfile.DefaultMaxTextBytes || !utf8.ValidString(id) || !strings.HasSuffix(id, "...[TRUNCATED]") {
		t.Fatal("bad truncation")
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"private-password", "sk-fake-credential", "explicit-secret", "business-secret", "sensitive-value"} {
		if bytes.Contains(data, []byte(v)) {
			t.Fatal("unsafe report")
		}
	}
}
