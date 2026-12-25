package recording

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	driver "github.com/go-sql-driver/mysql"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
	"github.com/resonaaaaa/AgentScope/trace"
)

const (
	DefaultRequestTimeout      = 5 * time.Second
	DefaultMaxEvents           = 10_000
	DefaultMaxDecodedBytes     = 32 << 20 // 32 MiB
	DefaultMaxSingleEventBytes = 4 << 20  // 4 MiB
	DefaultMaxConcurrent       = 2
	DefaultCacheMaxBytes       = 16 << 20 // 16 MiB
	DefaultCacheTTL            = 60 * time.Second
)

type BudgetOptions struct {
	RequestTimeout      time.Duration
	MaxEvents           uint64
	MaxDecodedBytes     int64
	MaxSingleEventBytes int64
	MaxConcurrent       int
	CacheMaxBytes       int64
	CacheTTL            time.Duration
}

func (o BudgetOptions) withDefaults() BudgetOptions {
	if o.RequestTimeout <= 0 {
		o.RequestTimeout = DefaultRequestTimeout
	}
	if o.MaxEvents == 0 {
		o.MaxEvents = DefaultMaxEvents
	}
	if o.MaxDecodedBytes <= 0 {
		o.MaxDecodedBytes = DefaultMaxDecodedBytes
	}
	if o.MaxSingleEventBytes <= 0 {
		o.MaxSingleEventBytes = DefaultMaxSingleEventBytes
	}
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = DefaultMaxConcurrent
	}
	if o.CacheMaxBytes <= 0 {
		o.CacheMaxBytes = DefaultCacheMaxBytes
	}
	if o.CacheTTL <= 0 {
		o.CacheTTL = DefaultCacheTTL
	}
	return o
}

type cacheKey struct {
	OwnerID    string
	TaskID     string
	AttemptID  string
	RunID      string
	ThroughSeq uint64
	Version    int
}

type projectedRun struct {
	summary    d.AttemptRunSummary
	events     []d.RunEventSummary
	calls      []d.RunCallSummary
	approxSize int64
	expiresAt  time.Time
}

type Reader struct {
	db      *sql.DB
	ownsDB  bool
	budget  BudgetOptions
	sem     chan struct{}
	mu      sync.Mutex
	cache   map[cacheKey]*projectedRun
	cached  int64
}

func Open(ctx context.Context, dsn string, opts BudgetOptions) (*Reader, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		return nil, errors.New("invalid recording read DSN")
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = false
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	r := NewFromDB(db, opts)
	r.ownsDB = true
	return r, nil
}

func NewFromDB(db *sql.DB, opts BudgetOptions) *Reader {
	b := opts.withDefaults()
	return &Reader{
		db:     db,
		budget: b,
		sem:    make(chan struct{}, b.MaxConcurrent),
		cache:  make(map[cacheKey]*projectedRun),
	}
}

func (r *Reader) Close() error {
	if r != nil && r.ownsDB && r.db != nil {
		return r.db.Close()
	}
	return nil
}

func (r *Reader) getCached(k cacheKey) (*projectedRun, bool) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.cache[k]
	if !ok {
		return nil, false
	}
	if now.After(p.expiresAt) {
		delete(r.cache, k)
		r.cached -= p.approxSize
		return nil, false
	}
	return p, true
}

func (r *Reader) putCached(k cacheKey, p *projectedRun) {
	if p.approxSize > r.budget.CacheMaxBytes {
		return
	}
	now := time.Now()
	p.expiresAt = now.Add(r.budget.CacheTTL)
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.cache[k]; ok {
		r.cached -= old.approxSize
		delete(r.cache, k)
	}
	for ck, cv := range r.cache {
		if now.After(cv.expiresAt) {
			r.cached -= cv.approxSize
			delete(r.cache, ck)
		}
	}
	for r.cached+p.approxSize > r.budget.CacheMaxBytes && len(r.cache) > 0 {
		for ck, cv := range r.cache {
			r.cached -= cv.approxSize
			delete(r.cache, ck)
			break
		}
	}
	r.cache[k] = p
	r.cached += p.approxSize
}

func (r *Reader) acquireProjection(ctx context.Context) error {
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return d.ErrRecordingUnavailable
	}
}

func (r *Reader) releaseProjection() {
	<-r.sem
}

type runHeader struct {
	lastSeq  uint64
	complete bool
	finished bool
	options  []byte
	outcome  []byte
}

func (r *Reader) readAndVerifyHeader(ctx context.Context, tx *sql.Tx, binding ports.AttemptBinding) (runHeader, error) {
	var (
		h       runHeader
		outcome []byte
	)
	err := tx.QueryRowContext(ctx,
		"SELECT last_sequence, complete, options, outcome FROM sdk_runs WHERE run_id = ?",
		binding.RunID,
	).Scan(&h.lastSeq, &h.complete, &h.options, &outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return h, as.ErrRunNotFound
	}
	if err != nil {
		return h, errors.Join(d.ErrRecordingUnavailable, err)
	}
	h.outcome = outcome
	h.finished = outcome != nil
	if h.lastSeq == 0 {
		return h, d.ErrRecordingCorrupt
	}

	var (
		seq       uint64
		eventID   string
		dataLen   int64
		eventData []byte
	)
	err = tx.QueryRowContext(ctx,
		"SELECT seq, event_id, OCTET_LENGTH(event_data), event_data FROM sdk_events WHERE run_id = ? AND seq = 1",
		binding.RunID,
	).Scan(&seq, &eventID, &dataLen, &eventData)
	if errors.Is(err, sql.ErrNoRows) {
		return h, d.ErrRecordingCorrupt
	}
	if err != nil {
		return h, errors.Join(d.ErrRecordingUnavailable, err)
	}
	if dataLen > r.budget.MaxSingleEventBytes {
		return h, d.ErrRecordingBudgetExceeded
	}
	var first as.ExecutionEvent
	if json.Unmarshal(eventData, &first) != nil || first.Sequence != 1 || first.EventID != eventID || first.RunID != binding.RunID || first.Kind != as.EventRunStarted {
		return h, d.ErrRecordingCorrupt
	}
	if !bytes.Equal(h.options, first.Payload) {
		return h, d.ErrRecordingCorrupt
	}
	if err := VerifyBindingMetadata(binding, first); err != nil {
		slog.Warn("recording binding metadata mismatch",
			"task_id", binding.TaskID,
			"attempt_id", binding.AttemptID,
			"run_id", binding.RunID,
		)
		return h, err
	}
	return h, nil
}

// VerifyBindingMetadata ensures RunStarted metadata strictly matches the Runtime Attempt binding.
func VerifyBindingMetadata(binding ports.AttemptBinding, runStarted as.ExecutionEvent) error {
	if runStarted.RunID != binding.RunID || runStarted.Kind != as.EventRunStarted {
		return d.ErrRecordingCorrupt
	}
	var opts as.RunOptions
	if err := json.Unmarshal(runStarted.Payload, &opts); err != nil {
		return d.ErrRecordingCorrupt
	}
	if len(opts.Metadata) == 0 {
		return d.ErrRecordingCorrupt
	}
	matchMeta := func(key, expected string) bool {
		raw, ok := opts.Metadata[key]
		if !ok {
			return false
		}
		var actual string
		if json.Unmarshal(raw, &actual) != nil {
			return false
		}
		return actual == expected
	}
	if !matchMeta("task_id", binding.TaskID) || !matchMeta("attempt_id", binding.AttemptID) {
		return d.ErrRecordingCorrupt
	}
	if binding.WorkerID != "" && !matchMeta("worker_id", binding.WorkerID) {
		return d.ErrRecordingCorrupt
	}
	return nil
}

func (r *Reader) InspectAttemptRun(ctx context.Context, binding ports.AttemptBinding, headOnly bool) (d.AttemptRunSummary, error) {
	rctx, cancel := context.WithTimeout(ctx, r.budget.RequestTimeout)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Microsecond)

	tx, err := r.db.BeginTx(rctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return d.AttemptRunSummary{
			ObservedAt:     now,
			AttemptID:      binding.AttemptID,
			RunID:          binding.RunID,
			RecordingState: d.RecordingStateUnavailable,
			DiagnosticCode: "recording_unavailable",
		}, nil
	}
	defer tx.Rollback()

	hdr, err := r.readAndVerifyHeader(rctx, tx, binding)
	if err != nil {
		return mapHeaderErrorToSummary(now, binding, err), nil
	}
	throughStr := strconv.FormatUint(hdr.lastSeq, 10)

	if headOnly {
		state := d.RecordingStateInProgress
		if hdr.complete && hdr.finished {
			state = d.RecordingStateComplete
		} else if binding.Terminal {
			state = d.RecordingStateIncomplete
		}
		return d.AttemptRunSummary{
			ObservedAt:      now,
			AttemptID:       binding.AttemptID,
			RunID:           binding.RunID,
			RecordingState:  state,
			ThroughSequence: throughStr,
		}, nil
	}

	ck := cacheKey{
		OwnerID:    binding.OwnerID,
		TaskID:     binding.TaskID,
		AttemptID:  binding.AttemptID,
		RunID:      binding.RunID,
		ThroughSeq: hdr.lastSeq,
		Version:    trace.Version,
	}
	if cached, ok := r.getCached(ck); ok {
		res := cached.summary
		res.ObservedAt = now
		return res, nil
	}

	proj, err := r.loadAndProjectTx(rctx, tx, binding, hdr, hdr.lastSeq, now)
	if err != nil {
		if errors.Is(err, d.ErrRecordingBudgetExceeded) {
			return d.AttemptRunSummary{
				ObservedAt:      now,
				AttemptID:       binding.AttemptID,
				RunID:           binding.RunID,
				RecordingState:  d.RecordingStateBudgetExceeded,
				ThroughSequence: throughStr,
				DiagnosticCode:  "recording_budget_exceeded",
			}, nil
		}
		if errors.Is(err, d.ErrRecordingCorrupt) {
			return d.AttemptRunSummary{
				ObservedAt:     now,
				AttemptID:      binding.AttemptID,
				RunID:          binding.RunID,
				RecordingState: d.RecordingStateCorrupt,
				DiagnosticCode: "recording_corrupt",
			}, nil
		}
		return d.AttemptRunSummary{
			ObservedAt:     now,
			AttemptID:      binding.AttemptID,
			RunID:          binding.RunID,
			RecordingState: d.RecordingStateUnavailable,
			DiagnosticCode: "recording_unavailable",
		}, nil
	}
	r.putCached(ck, proj)
	return proj.summary, nil
}

func mapHeaderErrorToSummary(now time.Time, binding ports.AttemptBinding, err error) d.AttemptRunSummary {
	base := d.AttemptRunSummary{
		ObservedAt: now,
		AttemptID:  binding.AttemptID,
		RunID:      binding.RunID,
	}
	switch {
	case errors.Is(err, as.ErrRunNotFound):
		base.RecordingState = d.RecordingStateNotFound
		base.DiagnosticCode = "run_not_found"
	case errors.Is(err, d.ErrRecordingBudgetExceeded):
		base.RecordingState = d.RecordingStateBudgetExceeded
		base.DiagnosticCode = "recording_budget_exceeded"
	case errors.Is(err, d.ErrRecordingCorrupt):
		base.RecordingState = d.RecordingStateCorrupt
		base.DiagnosticCode = "recording_corrupt"
	default:
		base.RecordingState = d.RecordingStateUnavailable
		base.DiagnosticCode = "recording_unavailable"
	}
	return base
}

func (r *Reader) loadAndProjectTx(
	ctx context.Context,
	tx *sql.Tx,
	binding ports.AttemptBinding,
	hdr runHeader,
	throughSeq uint64,
	now time.Time,
) (*projectedRun, error) {
	if throughSeq > r.budget.MaxEvents {
		return nil, d.ErrRecordingBudgetExceeded
	}
	if err := r.acquireProjection(ctx); err != nil {
		return nil, err
	}
	defer r.releaseProjection()

	rows, err := tx.QueryContext(ctx,
		"SELECT seq, event_id, OCTET_LENGTH(event_data), event_data FROM sdk_events WHERE run_id = ? AND seq <= ? ORDER BY seq ASC",
		binding.RunID, throughSeq,
	)
	if err != nil {
		return nil, errors.Join(d.ErrRecordingUnavailable, err)
	}
	defer rows.Close()

	var (
		events       []as.ExecutionEvent
		payloadSizes []int
		decodedBytes int64
		expectedSeq  uint64 = 1
	)
	for rows.Next() {
		var (
			seq     uint64
			eid     string
			dataLen int64
			raw     []byte
		)
		if err := rows.Scan(&seq, &eid, &dataLen, &raw); err != nil {
			return nil, errors.Join(d.ErrRecordingUnavailable, err)
		}
		if seq != expectedSeq {
			return nil, d.ErrRecordingCorrupt
		}
		if dataLen > r.budget.MaxSingleEventBytes || decodedBytes+dataLen > r.budget.MaxDecodedBytes {
			return nil, d.ErrRecordingBudgetExceeded
		}
		decodedBytes += dataLen
		var ev as.ExecutionEvent
		if err := json.Unmarshal(raw, &ev); err != nil || ev.Sequence != seq || ev.EventID != eid || ev.RunID != binding.RunID {
			return nil, d.ErrRecordingCorrupt
		}
		if seq == 1 && !bytes.Equal(hdr.options, ev.Payload) {
			return nil, d.ErrRecordingCorrupt
		}
		if seq == hdr.lastSeq && hdr.finished && (ev.Kind != as.EventRunFinished || !bytes.Equal(hdr.outcome, ev.Payload)) {
			return nil, d.ErrRecordingCorrupt
		}
		events = append(events, ev)
		payloadSizes = append(payloadSizes, len(ev.Payload))
		expectedSeq++
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Join(d.ErrRecordingUnavailable, err)
	}
	if uint64(len(events)) != throughSeq {
		return nil, d.ErrRecordingCorrupt
	}
	return BuildProjectedRun(binding, events, payloadSizes, now)
}

// BuildProjectedRun validates events via SDK ValidateEvents, projects via trace.FromEvents and inspect.Describe,
// and maps strictly whitelisted DTOs.
func BuildProjectedRun(binding ports.AttemptBinding, events []as.ExecutionEvent, payloadSizes []int, now time.Time) (*projectedRun, error) {
	if len(events) == 0 {
		return nil, d.ErrRecordingCorrupt
	}
	if err := VerifyBindingMetadata(binding, events[0]); err != nil {
		return nil, err
	}
	if err := as.ValidateEvents(binding.RunID, events); err != nil {
		return nil, d.ErrRecordingCorrupt
	}
	tr, err := trace.FromEvents(binding.RunID, events)
	if err != nil {
		return nil, d.ErrRecordingCorrupt
	}
	tl := inspect.Describe(tr)

	throughSeq := events[len(events)-1].Sequence
	throughStr := strconv.FormatUint(throughSeq, 10)

	state := d.RecordingStateComplete
	if !tl.Complete {
		if binding.Terminal {
			state = d.RecordingStateIncomplete
		} else {
			state = d.RecordingStateInProgress
		}
	}

	meta := &d.RunProjectionMeta{
		RunID:            tr.RunID,
		RecordingVersion: tl.Version,
		StartedAt:        tr.Start.At.UTC(),
		Status:           tl.Status,
		Complete:         tl.Complete,
		MissingRunEnd:    tl.MissingRunEnd,
		LastSequence:     throughStr,
	}
	if tr.End != nil {
		t := tr.End.At.UTC()
		meta.FinishedAt = &t
	}

	usageCalls := make([]d.UsageCallDTO, len(tl.Usage.Calls))
	for i, uc := range tl.Usage.Calls {
		dto := d.UsageCallDTO{
			StartSequence:  strconv.FormatUint(uc.Start, 10),
			FinalTokens:    uc.Final,
			ObservedTokens: uc.Observed,
			Conflict:       uc.Conflict,
		}
		if uc.FinalAt > 0 {
			dto.FinalAtSequence = strconv.FormatUint(uc.FinalAt, 10)
		}
		if uc.FrameAt > 0 {
			dto.FrameAtSequence = strconv.FormatUint(uc.FrameAt, 10)
		}
		usageCalls[i] = dto
	}

	summary := d.AttemptRunSummary{
		ObservedAt:      now,
		AttemptID:       binding.AttemptID,
		RunID:           binding.RunID,
		RecordingState:  state,
		ThroughSequence: throughStr,
		Run:             meta,
		Inspect: &d.InspectSummaryDTO{
			ModelCalls:       tl.ModelCalls,
			ToolCalls:        tl.ToolCalls,
			Pending:          tl.Pending,
			Failures:         tl.Failures,
			BusinessFailures: tl.BusinessFailures,
		},
		Usage: &d.UsageSummaryDTO{
			Status:          tl.Usage.Status,
			ConfirmedTokens: tl.Usage.Confirmed,
			ObservedTokens:  tl.Usage.Observed,
			MissingCalls:    tl.Usage.Missing,
			Invalid:         tl.Usage.Invalid,
			Calls:           usageCalls,
		},
	}

	// Build call summaries and map CallID -> (startSeq, kind) for events.
	callStartByID := make(map[string]struct {
		start string
		kind  string
	}, len(tr.Steps))
	calls := make([]d.RunCallSummary, len(tr.Steps))
	for i, step := range tr.Steps {
		ic := tl.Steps[i]
		startStr := strconv.FormatUint(step.Start.Sequence, 10)
		callStartByID[step.CallID] = struct {
			start string
			kind  string
		}{start: startStr, kind: step.Kind}

		cs := d.RunCallSummary{
			Kind:             ic.Kind,
			Status:           ic.Status,
			StartSequence:    startStr,
			StartedAt:        step.Start.At.UTC(),
			DeclarationIndex: ic.DeclarationIndex,
			Declarations:     ic.Declarations,
			Stream:           step.Stream,
			FrameCount:       len(ic.Frames),
			ToolName:         protection.ProtectText(step.Name),
			FailureStage:     ic.Stage,
			Prefix:           ic.Prefix,
		}
		if step.End != nil {
			cs.EndSequence = strconv.FormatUint(step.End.Sequence, 10)
			fin := step.End.At.UTC()
			cs.FinishedAt = &fin
		}
		if ic.Source > 0 {
			cs.SourceStartSequence = strconv.FormatUint(ic.Source, 10)
		}
		if len(ic.Frames) > 0 {
			frames := make([]string, len(ic.Frames))
			for j, f := range ic.Frames {
				frames[j] = strconv.FormatUint(f, 10)
			}
			cs.FrameSequences = frames
		}
		if step.BusinessError != nil {
			cs.ErrorKind = "business"
			cs.ErrorCode = protection.ProtectText(step.BusinessError.Code)
		}
		if step.Failure != nil {
			cs.ErrorKind = protection.ProtectText(string(step.Failure.Kind))
			cs.ErrorCode = protection.ProtectText(step.Failure.Code)
		}
		calls[i] = cs
	}

	eventSummaries := make([]d.RunEventSummary, len(events))
	for i, ev := range events {
		pLen := len(ev.Payload)
		if i < len(payloadSizes) {
			pLen = payloadSizes[i]
		}
		es := d.RunEventSummary{
			Sequence:     strconv.FormatUint(ev.Sequence, 10),
			EventID:      ev.EventID,
			Kind:         ev.Kind,
			At:           ev.At.UTC(),
			PayloadBytes: pLen,
		}
		if ev.CallID != "" {
			if info, ok := callStartByID[ev.CallID]; ok {
				es.CallStartSequence = info.start
				es.CallKind = info.kind
			}
		}
		eventSummaries[i] = es
	}

	approx := int64(len(eventSummaries)*128 + len(calls)*256 + 1024)
	return &projectedRun{
		summary:    summary,
		events:     eventSummaries,
		calls:      calls,
		approxSize: approx,
	}, nil
}

func (r *Reader) ListRunEvents(ctx context.Context, binding ports.AttemptBinding, throughSeq, afterSeq uint64, limit int) (d.RunEventsPage, error) {
	rctx, cancel := context.WithTimeout(ctx, r.budget.RequestTimeout)
	defer cancel()

	// Fast path from cache if caller pinned throughSeq.
	if throughSeq > 0 {
		ck := cacheKey{
			OwnerID:    binding.OwnerID,
			TaskID:     binding.TaskID,
			AttemptID:  binding.AttemptID,
			RunID:      binding.RunID,
			ThroughSeq: throughSeq,
			Version:    trace.Version,
		}
		if cached, ok := r.getCached(ck); ok {
			return sliceEventsPage(binding.RunID, throughSeq, cached.events, afterSeq, limit), nil
		}
	}

	tx, err := r.db.BeginTx(rctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return d.RunEventsPage{}, d.ErrRecordingUnavailable
	}
	defer tx.Rollback()

	hdr, err := r.readAndVerifyHeader(rctx, tx, binding)
	if err != nil {
		if errors.Is(err, as.ErrRunNotFound) {
			return d.RunEventsPage{}, d.ErrTaskNotFound
		}
		return d.RunEventsPage{}, err
	}
	if throughSeq == 0 {
		throughSeq = hdr.lastSeq
	} else if throughSeq > hdr.lastSeq {
		return d.RunEventsPage{}, d.ErrWindowInvalid
	}

	ck := cacheKey{
		OwnerID:    binding.OwnerID,
		TaskID:     binding.TaskID,
		AttemptID:  binding.AttemptID,
		RunID:      binding.RunID,
		ThroughSeq: throughSeq,
		Version:    trace.Version,
	}
	if cached, ok := r.getCached(ck); ok {
		return sliceEventsPage(binding.RunID, throughSeq, cached.events, afterSeq, limit), nil
	}

	// If within projection budget, build full projection so call links are populated and cached.
	if throughSeq <= r.budget.MaxEvents {
		proj, err := r.loadAndProjectTx(rctx, tx, binding, hdr, throughSeq, time.Now().UTC())
		if err == nil {
			r.putCached(ck, proj)
			return sliceEventsPage(binding.RunID, throughSeq, proj.events, afterSeq, limit), nil
		}
		if !errors.Is(err, d.ErrRecordingBudgetExceeded) {
			return d.RunEventsPage{}, err
		}
	}

	// Budget-exceeded fallback: bounded per-page metadata read without calling trace.FromEvents on partial data.
	rows, err := tx.QueryContext(rctx,
		"SELECT seq, event_id, OCTET_LENGTH(event_data), event_data FROM sdk_events WHERE run_id = ? AND seq > ? AND seq <= ? ORDER BY seq ASC LIMIT ?",
		binding.RunID, afterSeq, throughSeq, limit+1,
	)
	if err != nil {
		return d.RunEventsPage{}, errors.Join(d.ErrRecordingUnavailable, err)
	}
	defer rows.Close()

	var out []d.RunEventSummary
	for rows.Next() {
		var (
			seq     uint64
			eid     string
			dataLen int64
			raw     []byte
		)
		if err := rows.Scan(&seq, &eid, &dataLen, &raw); err != nil {
			return d.RunEventsPage{}, errors.Join(d.ErrRecordingUnavailable, err)
		}
		if dataLen > r.budget.MaxSingleEventBytes {
			return d.RunEventsPage{}, d.ErrRecordingBudgetExceeded
		}
		var ev as.ExecutionEvent
		if json.Unmarshal(raw, &ev) != nil || ev.Sequence != seq || ev.EventID != eid || ev.RunID != binding.RunID {
			return d.RunEventsPage{}, d.ErrRecordingCorrupt
		}
		out = append(out, d.RunEventSummary{
			Sequence:     strconv.FormatUint(seq, 10),
			EventID:      eid,
			Kind:         ev.Kind,
			At:           ev.At.UTC(),
			PayloadBytes: len(ev.Payload),
		})
	}
	if err := rows.Err(); err != nil {
		return d.RunEventsPage{}, errors.Join(d.ErrRecordingUnavailable, err)
	}
	page := d.RunEventsPage{
		RunID:           binding.RunID,
		ThroughSequence: strconv.FormatUint(throughSeq, 10),
		Events:          out,
	}
	if len(out) > limit {
		page.Events = out[:limit]
		page.NextAfter = page.Events[limit-1].Sequence
	}
	if page.Events == nil {
		page.Events = []d.RunEventSummary{}
	}
	return page, nil
}

func sliceEventsPage(runID string, throughSeq uint64, all []d.RunEventSummary, afterSeq uint64, limit int) d.RunEventsPage {
	var matched []d.RunEventSummary
	for _, e := range all {
		seq, _ := strconv.ParseUint(e.Sequence, 10, 64)
		if seq <= afterSeq {
			continue
		}
		matched = append(matched, e)
		if len(matched) > limit {
			break
		}
	}
	page := d.RunEventsPage{
		RunID:           runID,
		ThroughSequence: strconv.FormatUint(throughSeq, 10),
		Events:          matched,
	}
	if len(matched) > limit {
		page.Events = matched[:limit]
		page.NextAfter = page.Events[limit-1].Sequence
	}
	if page.Events == nil {
		page.Events = []d.RunEventSummary{}
	}
	return page
}

func (r *Reader) ListRunCalls(ctx context.Context, binding ports.AttemptBinding, throughSeq, afterSeq uint64, startSeq *uint64, limit int) (d.RunCallsPage, error) {
	rctx, cancel := context.WithTimeout(ctx, r.budget.RequestTimeout)
	defer cancel()

	if throughSeq > 0 {
		ck := cacheKey{
			OwnerID:    binding.OwnerID,
			TaskID:     binding.TaskID,
			AttemptID:  binding.AttemptID,
			RunID:      binding.RunID,
			ThroughSeq: throughSeq,
			Version:    trace.Version,
		}
		if cached, ok := r.getCached(ck); ok {
			return sliceCallsPage(binding.RunID, throughSeq, cached.calls, afterSeq, startSeq, limit), nil
		}
	}

	tx, err := r.db.BeginTx(rctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return d.RunCallsPage{}, d.ErrRecordingUnavailable
	}
	defer tx.Rollback()

	hdr, err := r.readAndVerifyHeader(rctx, tx, binding)
	if err != nil {
		if errors.Is(err, as.ErrRunNotFound) {
			return d.RunCallsPage{}, d.ErrTaskNotFound
		}
		return d.RunCallsPage{}, err
	}
	if throughSeq == 0 {
		throughSeq = hdr.lastSeq
	} else if throughSeq > hdr.lastSeq {
		return d.RunCallsPage{}, d.ErrWindowInvalid
	}

	ck := cacheKey{
		OwnerID:    binding.OwnerID,
		TaskID:     binding.TaskID,
		AttemptID:  binding.AttemptID,
		RunID:      binding.RunID,
		ThroughSeq: throughSeq,
		Version:    trace.Version,
	}
	if cached, ok := r.getCached(ck); ok {
		return sliceCallsPage(binding.RunID, throughSeq, cached.calls, afterSeq, startSeq, limit), nil
	}

	proj, err := r.loadAndProjectTx(rctx, tx, binding, hdr, throughSeq, time.Now().UTC())
	if err != nil {
		return d.RunCallsPage{}, err
	}
	r.putCached(ck, proj)
	return sliceCallsPage(binding.RunID, throughSeq, proj.calls, afterSeq, startSeq, limit), nil
}

func sliceCallsPage(runID string, throughSeq uint64, all []d.RunCallSummary, afterSeq uint64, startSeq *uint64, limit int) d.RunCallsPage {
	var matched []d.RunCallSummary
	for _, c := range all {
		seq, _ := strconv.ParseUint(c.StartSequence, 10, 64)
		if startSeq != nil {
			if seq == *startSeq {
				matched = append(matched, c)
				break
			}
			continue
		}
		if seq <= afterSeq {
			continue
		}
		matched = append(matched, c)
		if len(matched) > limit {
			break
		}
	}
	page := d.RunCallsPage{
		RunID:           runID,
		ThroughSequence: strconv.FormatUint(throughSeq, 10),
		Calls:           matched,
	}
	if startSeq == nil && len(matched) > limit {
		page.Calls = matched[:limit]
		page.NextAfter = page.Calls[limit-1].StartSequence
	}
	if page.Calls == nil {
		page.Calls = []d.RunCallSummary{}
	}
	return page
}

func (r *Reader) GetRunEventRaw(ctx context.Context, binding ports.AttemptBinding, seq uint64) ([]byte, error) {
	rctx, cancel := context.WithTimeout(ctx, r.budget.RequestTimeout)
	defer cancel()

	tx, err := r.db.BeginTx(rctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, d.ErrRecordingUnavailable
	}
	defer tx.Rollback()

	hdr, err := r.readAndVerifyHeader(rctx, tx, binding)
	if err != nil {
		if errors.Is(err, as.ErrRunNotFound) {
			return nil, d.ErrTaskNotFound
		}
		return nil, err
	}
	if seq == 0 || seq > hdr.lastSeq {
		return nil, d.ErrTaskNotFound
	}
	var (
		eid     string
		dataLen int64
		raw     []byte
	)
	err = tx.QueryRowContext(rctx,
		"SELECT event_id, OCTET_LENGTH(event_data), event_data FROM sdk_events WHERE run_id = ? AND seq = ?",
		binding.RunID, seq,
	).Scan(&eid, &dataLen, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, d.ErrTaskNotFound
	}
	if err != nil {
		return nil, errors.Join(d.ErrRecordingUnavailable, err)
	}
	if dataLen > r.budget.MaxSingleEventBytes {
		return nil, d.ErrPreviewRejected
	}
	var ev as.ExecutionEvent
	if json.Unmarshal(raw, &ev) != nil || ev.Sequence != seq || ev.EventID != eid || ev.RunID != binding.RunID {
		return nil, d.ErrRecordingCorrupt
	}
	return ev.Payload, nil
}
