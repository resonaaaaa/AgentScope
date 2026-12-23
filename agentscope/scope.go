package agentscope

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"strings"
	"sync"
)

type scopeState uint8

const (
	scopeClosed scopeState = iota
	scopeOpen
	scopeClosing
)

// Scope owns its registration state and registry snapshot. Injected resources
// remain caller-owned and must stay available while runs are active.
type Scope struct {
	observer Observer
	mu       sync.Mutex
	state    scopeState
	config   ScopeConfig
	active   map[string]*Run
}

func missing(dep any) bool {
	v := reflect.ValueOf(dep)
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Pointer, reflect.Map, reflect.Func, reflect.Chan, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func NewScope(config ScopeConfig) (*Scope, error) { return NewScopeWithObserver(config, nil) }

// NewScopeWithObserver attaches an optional, caller-owned lifecycle observer.
func NewScopeWithObserver(config ScopeConfig, observer Observer) (*Scope, error) {
	switch config.Mode {
	case ModeLive:
	case ModeRecord:
		if missing(config.Recorder) {
			return nil, validationError("NewScope", "", ErrInvalidConfig, errors.New("recorder required"))
		}
	case ModeReplay:
		if missing(config.SnapshotReader) {
			return nil, validationError("NewScope", "", ErrInvalidConfig, errors.New("snapshot reader required"))
		}
	default:
		return nil, validationError("NewScope", "", ErrInvalidConfig, errors.New("invalid mode"))
	}
	config.ToolRegistry = config.ToolRegistry.snapshot()
	return &Scope{observer: observer, config: config, state: scopeOpen, active: make(map[string]*Run)}, nil
}

func (s *Scope) ToolRegistry() *ToolRegistry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config.ToolRegistry
}

// StartRun reserves the run before performing any recording I/O.
func (s *Scope) StartRun(ctx context.Context, opts RunOptions) (*Run, error) {
	if ctx == nil {
		return nil, validationError("StartRun", "", ErrInvalidConfig, nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !opts.valid() || opts.StrictReplay && opts.ReplaySourceRunID == "" {
		return nil, ErrInvalidConfig
	}
	for key, value := range opts.Metadata {
		if !json.Valid(value) || strings.TrimSpace(key) == "" {
			return nil, ErrInvalidConfig
		}
	}
	payload, err := json.Marshal(opts)
	if err != nil {
		return nil, validationError("StartRun", "", ErrInvalidConfig, err)
	}
	var options RunOptions
	if err = json.Unmarshal(payload, &options); err != nil {
		return nil, err
	}
	options.StrictReplay = opts.StrictReplay
	r := &Run{id: newID(), scope: s, parent: ctx, state: runOpen, options: options, active: make(map[string]*operation)}
	s.mu.Lock()
	if s.state != scopeOpen {
		s.mu.Unlock()
		return nil, validationError("StartRun", "", ErrScopeClosed, nil)
	}
	r.mode = s.config.Mode
	if (r.mode == ModeReplay) != (opts.ReplaySourceRunID != "") || strings.TrimSpace(opts.ReplaySourceRunID) != opts.ReplaySourceRunID {
		s.mu.Unlock()
		return nil, validationError("StartRun", "", ErrInvalidConfig, nil)
	}
	reader := s.config.SnapshotReader
	r.models = make(map[string]*modelRecord)
	r.used = make(map[identity]bool)
	if s.config.Mode == ModeRecord {
		r.events.recorder = s.config.Recorder
	}
	r.events.runID = r.id
	s.active[r.id] = r
	observer := s.observer
	s.mu.Unlock()

	r.observeStart(ctx, observer)
	if r.mode == ModeReplay {
		events, readErr := reader.Snapshot(ctx, opts.ReplaySourceRunID)
		if readErr == nil {
			r.history, readErr = indexHistory(opts.ReplaySourceRunID, events)
		}
		if readErr == nil && options.StrictReplay {
			readErr = r.history.checkStart(options)
		}
		if readErr != nil {
			s.unregister(r)
			r.observeEnd("", FailureStageReplayLookup, readErr)
			return nil, readErr
		}
	}
	if err := r.events.commit(ctx, ExecutionEvent{Kind: EventRunStarted, Payload: payload}, FailureStageStartedRecording); err != nil {
		s.unregister(r)
		r.observeEnd("", FailureStageStartedRecording, err)
		return nil, err
	}
	return r, nil
}

func (s *Scope) unregister(r *Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, r.id)
}

func (s *Scope) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == scopeClosed {
		return nil
	}
	if len(s.active) > 0 {
		return validationError("Close", "", ErrScopeHasActiveRuns, nil)
	}
	s.state = scopeClosing
	s.active = nil
	s.config = ScopeConfig{}
	s.observer = nil
	s.state = scopeClosed
	return nil
}
