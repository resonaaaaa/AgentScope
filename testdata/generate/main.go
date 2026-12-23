// Command generate records synthetic SDK histories. Run from the repository root.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"io"
	"os"
	"time"
)

var ctx = context.Background()

func must(err error) {
	if err != nil {
		panic(err)
	}
}

type stream struct {
	frames []as.Chunk
	end    error
}

func (s *stream) Close() error { return nil }
func (s *stream) Recv() (as.Chunk, error) {
	if len(s.frames) == 0 {
		return as.Chunk{}, s.end
	}
	c := s.frames[0]
	s.frames = s.frames[1:]
	return c, nil
}
func open(r *as.Run, key string, fail bool) *as.ModelCallStream {
	s, _, err := r.StreamModelCall(ctx, as.ModelRequest{Model: "local"}, as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) {
		frames := []as.Chunk{{Delta: as.ChunkDelta{Content: "local "}}, {}, {Delta: as.ChunkDelta{Content: "answer"}, FinishReason: new(as.FinishReasonStop)}}
		if fail {
			return &stream{frames, errors.New("interrupted")}, nil
		}
		return &stream{append(frames, as.Chunk{Usage: &as.Usage{TotalTokens: 50}}), io.EOF}, nil
	}), as.ModelCallOptions{InvocationKey: as.ModelInvocationKey(key)})
	must(err)
	return s
}
func record(name string) []as.ExecutionEvent {
	store := memory.New()
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: store})
	must(err)
	r, err := scope.StartRun(ctx, as.RunOptions{AgentType: "fixture", AgentVersion: "1", Input: as.TextEvidence("stock"), Config: []byte("{}")})
	must(err)
	out := as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence([]byte(`{"value":null,"stock":42}`))}
	tool := as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
		return as.ToolResult{Output: []byte("42")}, nil
	})
	direct := func(key string) {
		_, err := r.ExecuteToolDirect(ctx, as.ToolInvocationKey(key), as.ToolCallRequest{Name: "count", Arguments: []byte("{}")}, tool)
		must(err)
	}
	switch name {
	case "interleaved":
		a, b := open(r, "a", false), open(r, "b", false)
		for i := 0; i < 4; i++ {
			for _, s := range []*as.ModelCallStream{a, b} {
				_, err := s.Recv()
				must(err)
			}
			direct(fmt.Sprint(i))
		}
		for _, s := range []*as.ModelCallStream{b, a} {
			if _, err := s.Recv(); err != io.EOF {
				panic("expected EOF")
			}
			must(s.Close())
		}
	case "failed", "partial":
		s := open(r, "stream", true)
		for range 3 {
			_, err := s.Recv()
			must(err)
		}
		if _, err = s.Recv(); err == nil || err == io.EOF {
			panic("expected failure")
		}
		s.Close()
		out = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Kind: "provider", Code: "interrupted", Message: "stream interrupted"}}
	default:
		arg := 1
		if name == "diff-candidate" {
			arg = 2
			out.Output = as.JSONEvidence([]byte(`{"stock":41}`))
		}
		resp, ref, err := r.ModelCall(ctx, as.ModelRequest{Model: "local", Messages: []as.Message{{Role: as.RoleUser, Content: "stock"}}}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			v := as.ModelResponse{FinishReason: as.FinishReasonToolCall, Message: as.Message{Role: as.RoleAssistant, ToolCalls: []as.ToolCall{{Name: "lookup", ID: "tool", Arguments: []byte(fmt.Sprintf(`{"id": %d}`, arg))}}}}
			if name == "sync" {
				v.Usage = &as.Usage{TotalTokens: 30}
			}
			return v, nil
		}), as.ModelCallOptions{InvocationKey: "main"})
		must(err)
		_, err = r.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], tool)
		must(err)
		if name == "sync" {
			direct("direct")
		}
	}
	must(r.Finish(ctx, out))
	must(scope.Close())
	events, err := store.Snapshot(ctx, r.ID())
	must(err)
	if name == "partial" {
		events = events[:5]
	}
	ids := map[string]string{}
	for i := range events {
		e := &events[i]
		e.At = time.Unix(1700000000, int64(i)).UTC()
		e.EventID = fmt.Sprintf("event-%d", i+1)
		e.RunID = name
		if e.CallID != "" {
			if ids[e.CallID] == "" {
				ids[e.CallID] = fmt.Sprintf("call-%d", i+1)
			}
			e.CallID = ids[e.CallID]
		}
		for old, id := range ids {
			e.Payload = bytes.ReplaceAll(e.Payload, []byte(old), []byte(id))
		}
	}
	return events
}
func main() {
	for _, name := range []string{"sync", "failed", "partial", "interleaved", "diff-baseline", "diff-candidate"} {
		ev := record(name)
		var b bytes.Buffer
		must(snapshotfile.WriteSDKSnapshot(&b, ev))
		dir := "snapshots"
		if name[:3] == "dif" {
			dir = "diff"
		}
		must(os.WriteFile("testdata/"+dir+"/"+name+".json", b.Bytes(), 0600))
		if name == "sync" {
			b.Reset()
			must(snapshotfile.WriteDiagnostic(&b, ev))
			must(os.WriteFile("testdata/snapshots/diagnostic.json", b.Bytes(), 0600))
		}
	}
}
