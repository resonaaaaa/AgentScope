package eino

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type providerStream struct {
	reader *schema.StreamReader[*schema.Message]
	cancel context.CancelFunc
	once   sync.Once
}

func (e *modelExecutor) GenerateStream(ctx context.Context, req as.ModelRequest) (as.ModelStream, error) {
	messages, opts, err := providerInput(req)
	if err != nil {
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	reader, err := e.underlying.Stream(streamCtx, messages, opts...)
	if err != nil || reader == nil {
		cancel()
		if reader != nil {
			reader.Close()
		}
		if err == nil {
			err = fmt.Errorf("%w: nil provider stream", as.ErrModelProtocol)
		}
		return nil, err
	}
	return &providerStream{reader: reader, cancel: cancel}, nil
}

func (s *providerStream) Close() error {
	s.once.Do(func() {
		s.cancel()
		s.reader.Close()
	})
	return nil
}

func (s *providerStream) Recv() (as.Chunk, error) {
	msg, err := s.reader.Recv()
	if err != nil {
		return as.Chunk{}, err
	}
	chunk, err := toAgentScopeChunk(msg)
	if err != nil {
		return as.Chunk{}, chunkError{err}
	}
	return chunk, nil
}

// The SDK persists semantic codes rather than arbitrary provider error text.
type chunkError struct{ error }

func (e chunkError) Unwrap() error         { return e.error }
func (chunkError) ErrorKind() as.ErrorKind { return as.ErrorKindProtocol }
func (chunkError) ErrorCode() string       { return "eino.chunk_conversion" }

func streamError(err error) error {
	var semantic as.SemanticError
	if !errors.Is(err, ErrConversion) && errors.As(err, &semantic) && semantic.ErrorCode() == "eino.chunk_conversion" {
		return fmt.Errorf("%w: %w", ErrConversion, err)
	}
	return err
}

// Stream returns a single-consumer reader. Close it even when abandoning a
// partial response. Only the final metadata message carries the runtime ref.
func (m *ChatModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	call, err := m.prepare(ctx, messages, opts)
	if err != nil {
		return nil, err
	}
	stream, ref, err := call.run.StreamModelCall(ctx, call.request, call.executor, call.options)
	if err != nil {
		return nil, err
	}
	return forwardStream(ctx, stream, ref), nil
}

func forwardStream(ctx context.Context, stream *as.ModelCallStream, ref as.ModelCallRef) *schema.StreamReader[*schema.Message] {
	// Eino exposes downstream closure only through Send. Send a pull token
	// instead of prefetching data: the writer can observe Close even while
	// the sole consumer is blocked in the provider's Recv.
	pulls, writer := schema.Pipe[struct{}](0)
	pulls.SetAutomaticClose()
	stop := context.AfterFunc(ctx, pulls.Close)
	go func() {
		defer writer.Close()
		defer stop()
		for !writer.Send(struct{}{}, nil) {
		}
		// On cancellation the SDK owns termination and preserves the context error.
		if ctx.Err() == nil {
			stream.Close()
		}
	}()

	// Only the consumer accesses finished. If Close or cancellation wins
	// before a pull, surface the SDK terminal error instead of a clean EOF.
	finished := false
	return schema.StreamReaderWithConvert(pulls, func(struct{}) (*schema.Message, error) {
		chunk, err := stream.Recv()
		if err == nil {
			msg, convertErr := toEinoChunk(chunk)
			if convertErr == nil {
				return msg, nil
			}
			stream.Close()
			err = convertErr
		}
		finished = true
		pulls.Close()
		if err != io.EOF {
			return nil, streamError(err)
		}
		if _, err = stream.Result(); err != nil {
			return nil, streamError(err)
		}
		return &schema.Message{Role: schema.Assistant, Extra: map[string]any{modelOriginKey: ref}}, nil
	}, schema.WithOnEOF(func() (any, error) {
		if !finished {
			_, err := stream.Recv()
			return nil, streamError(err)
		}
		return nil, io.EOF
	}))
}
