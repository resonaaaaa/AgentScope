package agentscope

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

type StreamingModel interface {
	GenerateStream(context.Context, ModelRequest) (ModelStream, error)
}
type StreamingModelFunc func(context.Context, ModelRequest) (ModelStream, error)

func (f StreamingModelFunc) GenerateStream(ctx context.Context, req ModelRequest) (ModelStream, error) {
	return f(ctx, req)
}

// ModelStream has one reader. Close must interrupt a blocked Recv.
type ModelStream interface {
	Recv() (Chunk, error)
	Close() error
}

type streamResult struct {
	response ModelResponse
	err      error
}
type ModelCallStream struct {
	op        *operation
	source    ModelStream
	reading   atomic.Bool
	result    atomic.Pointer[streamResult]
	mu        sync.Mutex
	assembler assembler
	closeErr  error
	stop      func() bool
}

type replayStream struct {
	call *historicalCall
	next int
}

func (s *replayStream) Close() error { return nil }
func (s *replayStream) Recv() (Chunk, error) {
	if s.next < len(s.call.chunks) {
		c := s.call.chunks[s.next]
		s.next++
		return c, nil
	}
	f := s.call.end.Failure
	if f != nil && f.Stage != FailureStageResponseAssembly {
		return Chunk{}, f.restore()
	}
	return Chunk{}, io.EOF
}

func (r *Run) StreamModelCall(ctx context.Context, req ModelRequest, model StreamingModel, opts ModelCallOptions) (*ModelCallStream, ModelCallRef, error) {
	op, ref, err := r.startModel(ctx, req, model, opts, true)
	if err != nil {
		return nil, ModelCallRef{}, err
	}
	s := &ModelCallStream{op: op}
	if op.history != nil {
		failure := op.history.end.Failure
		if failure != nil && failure.Stage == FailureStageModelExecution {
			err = failure.restore()
		} else {
			s.source = &replayStream{call: op.history}
		}
	} else {
		s.source, err = model.GenerateStream(op.ctx, req)
	}
	if err == nil && missing(s.source) {
		err = ErrModelProtocol
	}
	if err != nil {
		if !missing(s.source) {
			s.source.Close()
		}
		return nil, ModelCallRef{}, op.finishModel(ModelResponse{}, err, FailureStageModelExecution)
	}
	s.mu.Lock()
	s.stop = context.AfterFunc(op.ctx, func() { s.mu.Lock(); defer s.mu.Unlock(); s.terminate(op.ctx.Err(), FailureStageModelStreamRecv) })
	s.mu.Unlock()
	return s, ref, nil
}

// Result never drives the stream. It returns ErrModelCallNotComplete until
// the terminal event has been processed.
func (s *ModelCallStream) Result() (ModelResponse, error) {
	result := s.result.Load()
	if result == nil {
		return ModelResponse{}, ErrModelCallNotComplete
	}
	return copyResponse(result.response), result.err
}

func terminalError(result *streamResult) error {
	if result.err != nil {
		return result.err
	}
	return io.EOF
}

// terminate serializes EOF, cancellation and Close. Recv performs its blocking
// read outside mu so that closing the provider can interrupt it.
func (s *ModelCallStream) terminate(err error, stage FailureStage) error {
	if done := s.result.Load(); done != nil {
		return terminalError(done)
	}
	s.stop()
	s.closeErr = s.source.Close()
	var resp ModelResponse
	if err == nil {
		resp, err = s.assembler.complete()
		stage = FailureStageResponseAssembly
	} else {
		s.assembler.abort()
	}
	err = s.op.finishModel(resp, err, stage)
	if err != nil {
		resp = ModelResponse{}
	}
	result := &streamResult{resp, err}
	s.result.Store(result)
	return terminalError(result)
}

func (s *ModelCallStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.terminate(ErrModelStreamClosed, FailureStageModelStreamRecv)
	return s.closeErr
}

func (s *ModelCallStream) Recv() (Chunk, error) {
	if !s.reading.CompareAndSwap(false, true) {
		return Chunk{}, ErrConcurrentStreamRecv
	}
	defer s.reading.Store(false)
	if done := s.result.Load(); done != nil {
		return Chunk{}, terminalError(done)
	}
	chunk, err := s.source.Recv()
	s.mu.Lock()
	defer s.mu.Unlock()
	if done := s.result.Load(); done != nil {
		return Chunk{}, terminalError(done)
	}
	if cause := s.op.ctx.Err(); cause != nil {
		return Chunk{}, s.terminate(cause, FailureStageModelStreamRecv)
	}
	if err == io.EOF {
		return Chunk{}, s.terminate(nil, FailureStageResponseAssembly)
	}
	if err != nil {
		stage := FailureStageModelStreamRecv
		if errors.Is(err, ErrRecording) {
			stage = FailureStageChunkRecording
		}
		return Chunk{}, s.terminate(err, stage)
	}
	event := encoded(EventModelStreamChunk, chunk)
	event.CallID = s.op.id
	if err = s.op.run.events.commit(s.op.ctx, event, FailureStageChunkRecording); err != nil {
		return Chunk{}, s.terminate(err, FailureStageChunkRecording)
	}
	if err = s.assembler.apply(chunk); err != nil {
		return Chunk{}, s.terminate(err, FailureStageResponseAssembly)
	}
	return chunk, nil
}
