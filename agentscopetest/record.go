package agentscopetest

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

// RecordOptions supplies the Agent's current dependencies. Empty IDs are generated per case.
type RecordOptions struct {
	ID       string
	Run      recording.Run
	Model    agentscope.Model
	Tools    []agentscope.RegisteredTool
	Rules    *evaluate.RuleSet
	Baseline regression.LoadBaseline
}

// RecordCase runs an injected Agent against a fresh recorder and returns its raw snapshot for optional export.
func RecordCase(ctx context.Context, options RecordOptions, execute ExecuteAgent, credentials ...string) (regression.CaseResult, recording.Snapshot, error) {
	if options.ID == "" {
		options.ID = "case-" + rand.Text()
	}
	if options.Run.ID == "" {
		options.Run.ID = "run-" + rand.Text()
	}
	result := regression.CaseResult{ID: snapshotfile.DisplayText(options.ID, credentials...), Evidence: "recorded_candidate"}
	fail := func(stage string, err error, message string, snap recording.Snapshot) (regression.CaseResult, recording.Snapshot, error) {
		failed, err := helperError(result, stage, err, message)
		return failed, snap, err
	}
	if ctx == nil || execute == nil || options.Model == nil {
		return fail("setup", errors.New("recording requires context, model and Agent"), "recording dependencies are incomplete", recording.Snapshot{})
	}
	if strings.TrimSpace(options.ID) != options.ID {
		return fail("setup", errors.New("invalid case ID"), "case ID has leading or trailing whitespace", recording.Snapshot{})
	}
	if err := ctx.Err(); err != nil {
		return fail("record", err, "recording context ended", recording.Snapshot{})
	}
	recorder := &recording.InMemoryRecorder{}
	model, err := recording.NewRecordingModel(options.Model, recorder, options.Run.ID)
	if err != nil {
		return fail("setup", err, "could not configure recording model", recording.Snapshot{})
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, tool := range options.Tools {
		executor, err := recording.NewRecordingToolExecutor(tool.Definition.Name, tool.Executor, recorder, options.Run.ID)
		if err == nil {
			tool.Executor = executor
			err = registry.Register(tool)
		}
		if err != nil {
			return fail("setup", err, "could not register recording tool", recording.Snapshot{})
		}
	}
	_, runErr := recording.RecordRun(ctx, recorder, options.Run, func(ctx context.Context) (agentscope.Message, error) {
		return execute(ctx, options.Run.Input, model, registry)
	})
	if err := ctx.Err(); err != nil {
		return fail("record", errors.Join(err, runErr), "recording context ended", recording.Snapshot{})
	}
	snap, readErr := recorder.Snapshot(ctx, options.Run.ID)
	var writeErr *recording.WriteError
	if errors.As(runErr, &writeErr) {
		return fail("record", errors.Join(runErr, readErr), "could not complete the recording", snap)
	}
	if readErr != nil {
		return fail("snapshot", errors.Join(readErr, runErr), "could not read the new recording", snap)
	}
	if snap.Run.RecordingStatus != recording.RecordingComplete {
		return fail("record", recording.ErrInvalidRecording, "new recording is incomplete", snap)
	}
	result = regression.EvaluateCase(ctx, options.ID, regression.Resolution{Snapshot: snap}, options.Rules, options.Baseline, credentials...)
	result.Evidence = "recorded_candidate"
	return result, snap, resultError(result)
}
