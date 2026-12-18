package eino

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func TestStreamAbandonedBeforeRead(t *testing.T) {
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
	done := make(chan struct{})
	provider := streamFunc(func(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
		r, w := schema.Pipe[*schema.Message](0)
		go func() {
			defer close(done)
			defer w.Close()
			if !w.Send(&schema.Message{Content: "unread"}, nil) {
				t.Error("prefetched a chunk")
			}
			<-ctx.Done()
		}()
		return r, nil
	})
	adapter, err := NewChatModel(provider, Config{})
	must(t, err)
	reader, err := adapter.Stream(callContext(t.Context(), run, "idle"), nil)
	must(t, err)
	reader.Close()
	reader.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked writer leaked")
	}
	finishAfterClose(t, scope, run)
}

func TestStreamOpenFailure(t *testing.T) {
	openErr := errors.New("provider unavailable")
	for _, failure := range []error{nil, openErr} {
		scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
		var providerCtx context.Context
		adapter, err := NewChatModel(streamFunc(func(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
			providerCtx = ctx
			return nil, failure
		}), Config{})
		must(t, err)
		reader, err := adapter.Stream(callContext(t.Context(), run, "open"), nil)
		if failure == nil {
			requireError(t, err, as.ErrModelProtocol)
		} else {
			requireError(t, err, failure)
		}
		if reader != nil || providerCtx.Err() == nil {
			t.Fatal("open failure retained reader or provider context")
		}
		finish(t, scope, run)
	}
}
