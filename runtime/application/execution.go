package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/protection"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

const (
	DefaultPreviewMaxInputBytes  = 1 << 20 // 1 MiB input budget
	DefaultPreviewMaxOutputBytes = 16 << 10 // 16 KiB UTF-8 safe output cap
)

type PreviewPolicy struct {
	Enabled        bool
	AllowedFields  map[string]map[string]bool
	MaxInputBytes  int
	MaxOutputBytes int
}

func DefaultPreviewPolicy(enabled bool) PreviewPolicy {
	return PreviewPolicy{
		Enabled: enabled,
		AllowedFields: map[string]map[string]bool{
			"recording_event": {"payload": true},
			"checkpoint":      {"state": true},
			"effect":          {"business_key": true, "output": true},
		},
		MaxInputBytes:  DefaultPreviewMaxInputBytes,
		MaxOutputBytes: DefaultPreviewMaxOutputBytes,
	}
}

func (p PreviewPolicy) allows(resourceType, field string) bool {
	if !p.Enabled {
		return false
	}
	fields, ok := p.AllowedFields[resourceType]
	return ok && fields[field]
}

type ExecutionService struct {
	store                  ports.ExecutionStore
	recording              ports.RecordingReader
	preview                PreviewPolicy
	accessHistoryStartedAt time.Time
}

func NewExecutionService(
	store ports.ExecutionStore,
	recording ports.RecordingReader,
	preview PreviewPolicy,
	accessHistoryStartedAt time.Time,
) *ExecutionService {
	if preview.MaxInputBytes <= 0 {
		preview.MaxInputBytes = DefaultPreviewMaxInputBytes
	}
	if preview.MaxOutputBytes <= 0 {
		preview.MaxOutputBytes = DefaultPreviewMaxOutputBytes
	}
	if accessHistoryStartedAt.IsZero() {
		accessHistoryStartedAt = time.Now().UTC().Truncate(time.Microsecond)
	}
	return &ExecutionService{
		store:                  store,
		recording:              recording,
		preview:                preview,
		accessHistoryStartedAt: accessHistoryStartedAt.UTC().Truncate(time.Microsecond),
	}
}

type EffectsPage struct {
	Effects                []d.EffectSummary `json:"effects"`
	Next                   string            `json:"next_cursor,omitempty"`
	AccessHistoryStartedAt time.Time         `json:"access_history_started_at"`
}

type EffectAccessesPage struct {
	Accesses               []d.EffectAccessSummary `json:"accesses"`
	Next                   string                  `json:"next_cursor,omitempty"`
	AccessHistoryStartedAt time.Time               `json:"access_history_started_at"`
}

type effectsCursor struct {
	Kind      string    `json:"k"`
	TaskID    string    `json:"t"`
	CreatedAt time.Time `json:"c"`
	EffectID  string    `json:"e"`
}

type effectAccessesCursor struct {
	Kind      string `json:"k"`
	TaskID    string `json:"t"`
	EffectID  string `json:"e,omitempty"`
	AttemptID string `json:"a,omitempty"`
	AfterSeq  uint64 `json:"s"`
}

func (s *ExecutionService) GetExecution(ctx context.Context, owner, taskID string) (d.ExecutionSummary, error) {
	if !valid(owner, 64) {
		return d.ExecutionSummary{}, d.ErrUnauthorized
	}
	if !valid(taskID, 36) {
		return d.ExecutionSummary{}, d.ErrTaskNotFound
	}
	summary, err := s.store.GetExecutionSummary(ctx, owner, taskID)
	if err != nil {
		return d.ExecutionSummary{}, err
	}
	if summary.Attempts == nil {
		summary.Attempts = []d.ExecutionAttemptSummary{}
	}
	return summary, nil
}

func (s *ExecutionService) GetAttemptRun(ctx context.Context, owner, taskID, attemptID string, headOnly bool) (d.AttemptRunSummary, error) {
	if !valid(owner, 64) {
		return d.AttemptRunSummary{}, d.ErrUnauthorized
	}
	if !valid(taskID, 36) || !valid(attemptID, 36) {
		return d.AttemptRunSummary{}, d.ErrTaskNotFound
	}
	binding, err := s.store.GetAttemptBinding(ctx, owner, taskID, attemptID)
	if err != nil {
		return d.AttemptRunSummary{}, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if binding.RunID == "" {
		return d.AttemptRunSummary{
			ObservedAt:     now,
			AttemptID:      binding.AttemptID,
			RecordingState: d.RecordingStateUnbound,
		}, nil
	}
	if s.recording == nil {
		return d.AttemptRunSummary{
			ObservedAt:     now,
			AttemptID:      binding.AttemptID,
			RunID:          binding.RunID,
			RecordingState: d.RecordingStateDisabled,
		}, nil
	}
	res, err := s.recording.InspectAttemptRun(ctx, binding, headOnly)
	if err != nil {
		return d.AttemptRunSummary{}, err
	}
	if res.ObservedAt.IsZero() {
		res.ObservedAt = now
	}
	res.AttemptID = binding.AttemptID
	res.RunID = binding.RunID
	return res, nil
}

func (s *ExecutionService) ListRunEvents(ctx context.Context, owner, taskID, attemptID string, throughSeq, afterSeq uint64, limit int) (d.RunEventsPage, error) {
	if !valid(owner, 64) {
		return d.RunEventsPage{}, d.ErrUnauthorized
	}
	if limit < 1 || limit > 100 {
		return d.RunEventsPage{}, d.ErrInvalidRequest
	}
	if !valid(taskID, 36) || !valid(attemptID, 36) {
		return d.RunEventsPage{}, d.ErrTaskNotFound
	}
	binding, err := s.store.GetAttemptBinding(ctx, owner, taskID, attemptID)
	if err != nil {
		return d.RunEventsPage{}, err
	}
	if binding.RunID == "" {
		return d.RunEventsPage{}, d.ErrTaskNotFound
	}
	if s.recording == nil {
		return d.RunEventsPage{}, d.ErrRecordingDisabled
	}
	page, err := s.recording.ListRunEvents(ctx, binding, throughSeq, afterSeq, limit)
	if err != nil {
		return d.RunEventsPage{}, err
	}
	if page.Events == nil {
		page.Events = []d.RunEventSummary{}
	}
	return page, nil
}

func (s *ExecutionService) ListRunCalls(ctx context.Context, owner, taskID, attemptID string, throughSeq, afterSeq uint64, startSeq *uint64, limit int) (d.RunCallsPage, error) {
	if !valid(owner, 64) {
		return d.RunCallsPage{}, d.ErrUnauthorized
	}
	if limit < 1 || limit > 100 {
		return d.RunCallsPage{}, d.ErrInvalidRequest
	}
	if !valid(taskID, 36) || !valid(attemptID, 36) {
		return d.RunCallsPage{}, d.ErrTaskNotFound
	}
	binding, err := s.store.GetAttemptBinding(ctx, owner, taskID, attemptID)
	if err != nil {
		return d.RunCallsPage{}, err
	}
	if binding.RunID == "" {
		return d.RunCallsPage{}, d.ErrTaskNotFound
	}
	if s.recording == nil {
		return d.RunCallsPage{}, d.ErrRecordingDisabled
	}
	page, err := s.recording.ListRunCalls(ctx, binding, throughSeq, afterSeq, startSeq, limit)
	if err != nil {
		return d.RunCallsPage{}, err
	}
	if page.Calls == nil {
		page.Calls = []d.RunCallSummary{}
	}
	return page, nil
}

func (s *ExecutionService) GetCheckpoint(ctx context.Context, owner, taskID, checkpointID string) (d.CheckpointMetadata, error) {
	if !valid(owner, 64) {
		return d.CheckpointMetadata{}, d.ErrUnauthorized
	}
	if !valid(taskID, 36) || !valid(checkpointID, 36) {
		return d.CheckpointMetadata{}, d.ErrTaskNotFound
	}
	return s.store.GetCheckpointMetadata(ctx, owner, taskID, checkpointID)
}

func (s *ExecutionService) ListEffects(ctx context.Context, owner, taskID, cursor string, limit int) (EffectsPage, error) {
	if !valid(owner, 64) {
		return EffectsPage{}, d.ErrUnauthorized
	}
	if limit < 1 || limit > 100 {
		return EffectsPage{}, d.ErrInvalidRequest
	}
	if !valid(taskID, 36) {
		return EffectsPage{}, d.ErrTaskNotFound
	}
	var before *ports.EffectCursor
	if cursor != "" {
		var c effectsCursor
		if err := decodeOpaqueCursor(cursor, &c); err != nil || c.Kind != "effects" || c.TaskID != taskID || c.CreatedAt.IsZero() || !valid(c.EffectID, 36) {
			return EffectsPage{}, d.ErrInvalidRequest
		}
		before = &ports.EffectCursor{CreatedAt: c.CreatedAt.UTC(), EffectID: c.EffectID}
	}
	records, err := s.store.ListEffects(ctx, owner, taskID, before, limit+1)
	if err != nil {
		return EffectsPage{}, err
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	items := make([]d.EffectSummary, len(records))
	for i, r := range records {
		items[i] = d.EffectSummary{
			EffectID:           r.EffectID,
			TaskID:             r.TaskID,
			BusinessKeyPreview: protectBusinessKeyPreview(r.EffectKey),
			AttemptID:          r.AttemptID,
			CreatedAt:          r.CreatedAt.UTC(),
			Status:             "recorded",
			OutputBytes:        r.OutputBytes,
		}
	}
	page := EffectsPage{
		Effects:                items,
		AccessHistoryStartedAt: s.accessHistoryStartedAt,
	}
	if hasMore {
		last := records[len(records)-1]
		next, err := encodeOpaqueCursor(effectsCursor{
			Kind:      "effects",
			TaskID:    taskID,
			CreatedAt: last.CreatedAt.UTC(),
			EffectID:  last.EffectID,
		})
		if err != nil {
			return EffectsPage{}, err
		}
		page.Next = next
	}
	return page, nil
}

func (s *ExecutionService) ListEffectAccesses(ctx context.Context, owner, taskID, effectID, attemptID, cursor string, limit int) (EffectAccessesPage, error) {
	if !valid(owner, 64) {
		return EffectAccessesPage{}, d.ErrUnauthorized
	}
	if limit < 1 || limit > 100 {
		return EffectAccessesPage{}, d.ErrInvalidRequest
	}
	if !valid(taskID, 36) {
		return EffectAccessesPage{}, d.ErrTaskNotFound
	}
	if effectID != "" && !valid(effectID, 36) {
		return EffectAccessesPage{}, d.ErrTaskNotFound
	}
	if attemptID != "" && !valid(attemptID, 36) {
		return EffectAccessesPage{}, d.ErrInvalidRequest
	}
	var afterSeq uint64
	if cursor != "" {
		var c effectAccessesCursor
		if err := decodeOpaqueCursor(cursor, &c); err != nil || c.Kind != "effect_accesses" || c.TaskID != taskID || c.EffectID != effectID || c.AttemptID != attemptID || c.AfterSeq == 0 {
			return EffectAccessesPage{}, d.ErrInvalidRequest
		}
		afterSeq = c.AfterSeq
	}
	rows, err := s.store.ListEffectAccesses(ctx, owner, taskID, effectID, attemptID, afterSeq, limit+1)
	if err != nil {
		return EffectAccessesPage{}, err
	}
	if rows == nil {
		rows = []d.EffectAccessSummary{}
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	page := EffectAccessesPage{
		Accesses:               rows,
		AccessHistoryStartedAt: s.accessHistoryStartedAt,
	}
	if hasMore {
		lastSeq, err := strconv.ParseUint(rows[len(rows)-1].AccessSeq, 10, 64)
		if err != nil {
			return EffectAccessesPage{}, d.ErrInternal
		}
		next, err := encodeOpaqueCursor(effectAccessesCursor{
			Kind:      "effect_accesses",
			TaskID:    taskID,
			EffectID:  effectID,
			AttemptID: attemptID,
			AfterSeq:  lastSeq,
		})
		if err != nil {
			return EffectAccessesPage{}, err
		}
		page.Next = next
	}
	return page, nil
}

func (s *ExecutionService) Preview(ctx context.Context, owner, taskID string, req d.PreviewRequest) (d.PreviewResponse, error) {
	if !valid(owner, 64) {
		return d.PreviewResponse{}, d.ErrUnauthorized
	}
	if !valid(taskID, 36) {
		return d.PreviewResponse{}, d.ErrTaskNotFound
	}
	switch req.ResourceType {
	case "recording_event", "checkpoint", "effect":
	default:
		return d.PreviewResponse{}, d.ErrInvalidRequest
	}
	if !valid(req.Field, 64) {
		return d.PreviewResponse{}, d.ErrInvalidRequest
	}
	if !s.preview.Enabled {
		return d.PreviewResponse{}, d.ErrPreviewDisabled
	}
	if !s.preview.allows(req.ResourceType, req.Field) {
		return d.PreviewResponse{}, d.ErrForbidden
	}

	var (
		raw    []byte
		isJSON bool
	)
	switch req.ResourceType {
	case "recording_event":
		if !valid(req.AttemptID, 36) || req.Sequence == "" {
			return d.PreviewResponse{}, d.ErrInvalidRequest
		}
		seq, err := strconv.ParseUint(req.Sequence, 10, 64)
		if err != nil || seq == 0 {
			return d.PreviewResponse{}, d.ErrInvalidRequest
		}
		binding, err := s.store.GetAttemptBinding(ctx, owner, taskID, req.AttemptID)
		if err != nil {
			return d.PreviewResponse{}, err
		}
		if binding.RunID == "" {
			return d.PreviewResponse{}, d.ErrTaskNotFound
		}
		if s.recording == nil {
			return d.PreviewResponse{}, d.ErrRecordingDisabled
		}
		raw, err = s.recording.GetRunEventRaw(ctx, binding, seq)
		if err != nil {
			return d.PreviewResponse{}, err
		}
		isJSON = true
	case "checkpoint":
		if !valid(req.CheckpointID, 36) {
			return d.PreviewResponse{}, d.ErrInvalidRequest
		}
		var err error
		raw, err = s.store.GetCheckpointRawState(ctx, owner, taskID, req.CheckpointID)
		if err != nil {
			return d.PreviewResponse{}, err
		}
		isJSON = true
	case "effect":
		if !valid(req.EffectID, 36) {
			return d.PreviewResponse{}, d.ErrInvalidRequest
		}
		eff, err := s.store.GetEffectRaw(ctx, owner, taskID, req.EffectID)
		if err != nil {
			return d.PreviewResponse{}, err
		}
		switch req.Field {
		case "business_key":
			raw = []byte(eff.EffectKey)
			isJSON = false
		case "output":
			raw = eff.Output
			isJSON = true
		default:
			return d.PreviewResponse{}, d.ErrForbidden
		}
	}

	origLen := int64(len(raw))
	if len(raw) > s.preview.MaxInputBytes || !utf8.Valid(raw) {
		return d.PreviewResponse{}, d.ErrPreviewRejected
	}

	var sanitized string
	if isJSON {
		out, err := sanitizeJSONPreview(raw)
		if err != nil {
			return d.PreviewResponse{}, d.ErrPreviewRejected
		}
		sanitized = out
	} else {
		sanitized = protection.ProtectText(string(raw))
	}

	content, truncated := truncateUTF8Safe(sanitized, s.preview.MaxOutputBytes)
	return d.PreviewResponse{
		ResourceType:  req.ResourceType,
		Field:         req.Field,
		Content:       content,
		Truncated:     truncated,
		OriginalBytes: origLen,
	}, nil
}

func protectBusinessKeyPreview(raw string) string {
	protected := protection.ProtectText(raw)
	if protected == "[REDACTED]" {
		return protected
	}
	const maxPreviewBytes = 64
	if len(protected) <= maxPreviewBytes {
		return protected
	}
	cut, _ := truncateUTF8Safe(protected, maxPreviewBytes)
	return cut + "..."
}

func sanitizeJSONPreview(raw []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return "", err
	}
	if err := dec.Decode(&struct{}{}); err == nil {
		return "", errors.New("trailing json")
	}
	cleaned := redactValue(val)
	out, err := json.MarshalIndent(cleaned, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func redactValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveKey(k) {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = redactValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactValue(item)
		}
		return out
	case string:
		return protection.ProtectText(x)
	default:
		return x
	}
}

func isSensitiveKey(key string) bool {
	k := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
	switch k {
	case "apikey", "token", "secret", "password", "passwd", "pwd", "authorization", "proxyauthorization",
		"accesstoken", "refreshtoken", "authtoken", "credential", "credentials", "clientsecret", "privatekey",
		"cookie", "setcookie", "databaseurl", "mysqltestdsn", "mysqldsn", "dsn":
		return true
	}
	for _, suffix := range []string{"apikey", "password", "accesstoken", "refreshtoken", "authtoken", "clientsecret", "privatekey", "mysqldsn", "mysqltestdsn", "secretkey", "databaseurl"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

func truncateUTF8Safe(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}
