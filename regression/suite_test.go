// Tests exact Suite decoding, rule parity, ordered execution and partial failures.
package regression

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

const ruleConfig = `{"schema_version":"1.0.0","rules":[{"id":"lookup","type":"tool.arguments","tool":"lookup","path":"/id","expected":1}]}`
const ruleSets = `[{"id":"r","config":` + ruleConfig + `}]`
const candidate = `{"kind":"snapshot","path":"fixture"}`
const oneCase = `{"id":"case","rule_set":"r","candidate":` + candidate + `}`

func config(sets, cases string) []byte {
	return []byte(`{"schema_version":"1.0.0","rule_sets":` + sets + `,"cases":` + cases + `}`)
}

func parse(t *testing.T, data []byte) Suite {
	t.Helper()
	s, err := ParseSuite(data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func load(t *testing.T, name string) Resolution {
	t.Helper()
	f, err := os.Open("../testdata/diff/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	loaded, err := (snapshotfile.Loader{}).Load(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	return Resolution{loaded.Snapshot, loaded.Format}
}

func TestInvalidSuite(t *testing.T) {
	for _, tc := range []struct{ sets, cases, at string }{
		{ruleSets, "[]", "cases"},
		{"[]", "[" + oneCase + "]", "rule_sets"},
		{ruleSets, "[" + oneCase + "," + oneCase + "]", "cases[1].id"},
		{ruleSets, `[{"id":"case","rule_set":"unknown","candidate":` + candidate + `}]`, "cases[0].rule_set"},
		{ruleSets, `[{"id":"case","rule_set":"r","candidate":` + candidate + `,"baseline":null}]`, "cases[0].baseline"},
		{ruleSets, `[{"id":"case","rule_set":"r","candidate":{"kind":"run","run_id":"x","path":"y"}}]`, "cases[0].candidate"},
		{ruleSets, `[{"id":"case","rule_set":"r","candidate":{"kind":"run","run_id":" x"}}]`, "cases[0].candidate"},
		{ruleSets, `[{"id":"case","rule_set":"r","candidate":` + candidate + `,"\u0069d":"x"}]`, "cases[0]"},
		{ruleSets, `[{"id":"case","rule_set":"r","candidate":` + candidate + `,"command":"a"}]`, "cases[0]"},
		{`[{"id":"r","config":` + ruleConfig + `},{"id":"r","config":` + ruleConfig + `}]`, "[" + oneCase + "]", "rule_sets[1].id"},
		{`[{"id":"r","config":{"schema_version":"1.0.0","rules":[{"id":"x","type":"output.json","expected":null}]}}]`, "[" + oneCase + "]", "rule_sets[0].config"},
	} {
		if _, err := ParseSuite(config(tc.sets, tc.cases)); !errors.Is(err, ErrInvalidSuite) || !strings.Contains(err.Error(), tc.at) {
			t.Errorf("wanted %s, got %v", tc.at, err)
		}
	}
	valid := string(config(ruleSets, "["+oneCase+"]"))
	for _, invalid := range []string{valid + " []", strings.Replace(valid, "1.0.0", "2.0.0", 1), strings.Replace(valid, `"cases"`, `"Cases"`, 1), strings.Replace(valid, `"cases"`, `"cases":[],"cases"`, 1)} {
		if _, err := ParseSuite([]byte(invalid)); !errors.Is(err, ErrInvalidSuite) {
			t.Fatal("accepted invalid suite")
		}
	}
}

func TestSuiteOrderAndEvidence(t *testing.T) {
	s := parse(t, config(ruleSets, `[
 {"id":"fail","rule_set":"r","candidate":{"kind":"snapshot","path":"changed"},"baseline":{"kind":"snapshot","path":"base"}},
 {"id":"sk-private-case","rule_set":"r","candidate":{"kind":"snapshot","path":"changed"},"baseline":{"kind":"run","run_id":"missing"}},
 {"id":"pass","rule_set":"r","candidate":{"kind":"snapshot","path":"base"}}
 ]`))
	if !s.NeedsMySQL() {
		t.Fatal("missing baseline source")
	}
	base, changed := load(t, "diff-baseline"), load(t, "diff-candidate")
	var order []string
	result, err := s.Run(t.Context(), func(_ context.Context, src Source) (Resolution, error) {
		if src.Kind == RunSource {
			order = append(order, src.RunID)
			return Resolution{}, errors.New("private-db-content")
		}
		order = append(order, src.Path)
		if src.Path == "changed" {
			return changed, nil
		}
		return base, nil
	})
	if err != nil || !reflect.DeepEqual(order, []string{"changed", "base", "changed", "missing", "base"}) || result.Counts() != (Counts{3, 1, 1, 1}) {
		t.Fatalf("result %+v, order %v, err %v", result, order, err)
	}
	first, second := result.Cases[0], result.Cases[1]
	if first.Diff == nil || first.Diff.FirstDivergence == nil || second.Diff != nil || second.Error.Stage != "baseline" ||
		first.Evaluation.Results[0].Issues[0].Location.StartedSequence != 4 || !reflect.DeepEqual(first.Evaluation, second.Evaluation) {
		t.Fatal("missing retained evaluation or diff")
	}
	encoded, _ := json.Marshal(result)
	for _, v := range []string{"private-db-content", "sk-private-case", "Stock checked."} {
		if strings.Contains(string(encoded), v) {
			t.Fatal("unsafe report")
		}
	}
}

func TestSuiteCancellationAndRuleParity(t *testing.T) {
	const cfg = `{"schema_version":"1.0.0","rules":[{"id":"no-delete","type":"tool.count","tool":"delete","max":0},{"id":"null","type":"output.json","path":"/value","expected":null},{"id":"tokens","type":"budget.total_tokens","max":100}]}`
	s := parse(t, config(`[{"id":"r","config":`+cfg+`}]`, `[{"id":"one","rule_set":"r","candidate":`+candidate+`},{"id":"two","rule_set":"r","candidate":`+candidate+`}]`))
	trace := load(t, "diff-baseline")
	trace.Snapshot.Run.Output.Content = `{"value":null}`
	trace.Snapshot.Events[len(trace.Snapshot.Events)-1].Output.Content = trace.Snapshot.Run.Output.Content
	input, err := inspect.Build(trace.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := evaluate.ParseConfig([]byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	want, err := evaluate.Evaluate(input, rules)
	if err != nil || want.Results[2].Issues[0].Reason != evaluate.InsufficientEvidence {
		t.Fatal(want, err)
	}
	r, err := s.Run(t.Context(), func(context.Context, Source) (Resolution, error) { return trace, nil })
	if err != nil || !reflect.DeepEqual(&want, r.Cases[0].Evaluation) {
		t.Fatal("eval and suite diverged", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reads := 0
	r, err = s.Run(ctx, func(context.Context, Source) (Resolution, error) { reads++; cancel(); return trace, nil })
	if err != nil || reads != 1 || r.Counts().Errors != 2 || r.Cases[0].Error.Kind != "canceled" || r.Cases[1].Error.Kind != "canceled" {
		t.Fatal("cancellation", reads, r, err)
	}
	if (SuiteResult{}).Passed() {
		t.Fatal("zero suite report passed")
	}
}
