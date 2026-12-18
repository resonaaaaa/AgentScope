package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	analysis "github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/trace"
)

type budgetCase struct {
	Kind      string          `json:"kind"`
	Reference string          `json:"reference"`
	Budget    analysis.Budget `json:"budget"`
}

func validBudget(b analysis.Budget) bool {
	found := false
	for _, v := range []*int64{b.MaxTokens, b.MaxModels, b.MaxTools} {
		if v != nil {
			if *v < 0 {
				return false
			}
			found = true
		}
	}
	return found
}

func decodeBudget(data []byte, dst any) error {
	if _, ok := jsonvalue.Parse(data, false); !ok || !utf8.Valid(data) {
		return badArgs("invalid trace budget JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		return badArgs("invalid trace budget fields")
	}
	return nil
}

func evalSDK(ctx context.Context, kind, ref, path string, out io.Writer, asJSON bool) (bool, error) {
	data, err := readConfig(path)
	if err != nil {
		return false, err
	}
	var b analysis.Budget
	if decodeBudget(data, &b) != nil || !validBudget(b) {
		return false, badArgs("expected nonnegative SDK budget limits")
	}
	tr, err := loadSDK(ctx, kind, ref)
	if err != nil {
		return false, err
	}
	v := analysis.CheckBudget(tr, b)
	if asJSON {
		err = json.NewEncoder(out).Encode(v)
	} else {
		_, err = fmt.Fprintf(out, "%s models=%d tools=%d confirmed=%d observed=%d missing=%d\n", v.Status, len(v.ModelStarts), len(v.ToolStarts), v.Usage.Confirmed, v.Usage.Observed, v.Usage.Missing)
	}
	return v.Status == "passed", err
}

// Keep the v1 suite grammar unchanged. Sources are resolved in declaration order.
func runTraceSuite(ctx context.Context, path string, out io.Writer, asJSON bool) (int, error) {
	data, err := readConfig(path)
	if err != nil {
		return 0, err
	}
	var suite struct {
		Version string       `json:"schema_version"`
		Cases   []budgetCase `json:"cases"`
	}
	if decodeBudget(data, &suite) != nil || suite.Version != "trace-budget/1" || len(suite.Cases) == 0 {
		return 0, badArgs("invalid trace suite")
	}
	var inputs resolver
	defer inputs.close()
	cases := make([]regression.TraceCase, 0, len(suite.Cases))
	for _, c := range suite.Cases {
		if !validBudget(c.Budget) || strings.TrimSpace(c.Reference) == "" {
			return 0, badArgs("invalid trace case")
		}
		switch c.Kind {
		case "snapshot", "sdk-snapshot":
			if !filepath.IsAbs(c.Reference) {
				c.Reference = filepath.Join(filepath.Dir(path), c.Reference)
			}
		case "run", "sdk-run":
			if !validID(c.Reference) {
				return 0, badArgs("invalid run ID")
			}
		default:
			return 0, badArgs("unknown trace source")
		}
		load := func(ctx context.Context) (trace.Trace, error) {
			if sdkKind(c.Kind) {
				return loadSDK(ctx, c.Kind, c.Reference)
			}
			v, err := inputs.load(ctx, source{c.Kind, c.Reference})
			if err != nil {
				return trace.Trace{}, err
			}
			if v.Format == snapshotfile.DiagnosticExport {
				return trace.Trace{}, errors.New("diagnostics cannot establish budgets")
			}
			return trace.FromSnapshot(v.Snapshot)
		}
		cases = append(cases, regression.TraceCase{Load: load, Budget: c.Budget})
	}
	results := regression.CheckTraces(ctx, cases)
	if asJSON {
		err = json.NewEncoder(out).Encode(results)
	} else {
		for i, v := range results {
			if _, err = fmt.Fprintf(out, "case %d: %s\n", i+1, v.Status); err != nil {
				break
			}
		}
	}
	return results.ExitCode(), err
}
