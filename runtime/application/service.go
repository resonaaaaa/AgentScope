package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

type Service struct {
	store ports.Store
	now   func() time.Time
}

func New(store ports.Store) *Service {
	return &Service{store: store, now: func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }}
}

func valid(s string, n int) bool {
	return len(s) > 0 && len(s) <= n && strings.TrimSpace(s) == s && utf8.ValidString(s)
}

func freeze(req d.Definition) (d.Definition, string, error) {
	if req.SchemaVersion == "" {
		req.SchemaVersion = "1"
	}
	p := &req.Policy
	if p.MaxAttempts == 0 {
		p.MaxAttempts = 3
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = 300
	}
	if !valid(req.AgentType, 128) || !valid(req.AgentVersion, 64) || !valid(req.SchemaVersion, 64) || p.MaxAttempts < 1 || p.TimeoutSeconds < 1 || p.TimeoutSeconds > 9223372036 {
		return req, "", d.ErrInvalidTaskInput
	}
	if p.Deadline != nil {
		v := p.Deadline.UTC().Truncate(time.Microsecond)
		if v.Year() < 1000 || v.Year() > 9999 {
			return req, "", d.ErrInvalidTaskInput
		}
		p.Deadline = &v
	}
	if len(req.Config) == 0 {
		req.Config = json.RawMessage("{}")
	}
	for _, field := range []*json.RawMessage{&req.Input, &req.Config} {
		if len(*field) > 4<<20 || !utf8.Valid(*field) {
			return req, "", d.ErrInvalidTaskInput
		}
		value, ok := jsonvalue.Parse(*field, false)
		if !ok || value == nil {
			return req, "", d.ErrInvalidTaskInput
		}
		if _, ok := value.(map[string]any); field == &req.Config && !ok {
			return req, "", d.ErrInvalidTaskInput
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return req, "", d.ErrInvalidTaskInput
		}
		*field = raw
	}
	data, err := json.Marshal(req)
	if err != nil {
		return req, "", d.ErrInvalidTaskInput
	}
	return req, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (s *Service) Create(ctx context.Context, owner, key string, req d.Definition) (d.Task, bool, error) {
	if !valid(owner, 64) {
		return d.Task{}, false, d.ErrUnauthorized
	}
	if key != "" && !valid(key, 128) {
		return d.Task{}, false, d.ErrInvalidTaskInput
	}
	def, hash, err := freeze(req)
	if err != nil {
		return d.Task{}, false, err
	}
	now := s.now()
	t := d.Task{ID: d.NewID(), OwnerID: owner, Definition: def, CreatedAt: now, UpdatedAt: now, Status: d.Pending, Version: 1}
	created := true
	err = s.store.WithinTx(ctx, func(tx ports.Tx) error {
		if key != "" {
			saved, err := tx.Reserve(ctx, d.IdempotencyRecord{OwnerID: owner, Key: key, TaskID: t.ID, RequestHash: hash, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)})
			if err != nil {
				return err
			}
			if saved.TaskID != t.ID {
				if saved.RequestHash != hash {
					return d.ErrIdempotencyConflict
				}
				created = false
				t, err = tx.Lock(ctx, owner, saved.TaskID)
				return err
			}
		}
		if def.Policy.Deadline != nil && !def.Policy.Deadline.After(now) {
			return d.ErrInvalidTaskInput
		}
		if err := tx.Insert(ctx, t); err != nil {
			return err
		}
		return publish(ctx, tx, t, "TaskCreated")
	})
	if err != nil {
		return d.Task{}, false, err
	}
	return t, created, nil
}

func publish(ctx context.Context, tx ports.Tx, t d.Task, kind string) error {
	raw, err := json.Marshal(map[string]any{"status": t.Status, "version": t.Version})
	if err != nil {
		return err
	}
	e := d.TaskEvent{ID: d.NewID(), TaskID: t.ID, Type: kind, Payload: raw, CreatedAt: t.UpdatedAt}
	if err = tx.Append(ctx, e); err != nil {
		return err
	}
	return tx.Enqueue(ctx, e)
}

func (s *Service) Cancel(ctx context.Context, owner, id string) (d.Task, error) {
	if !valid(owner, 64) {
		return d.Task{}, d.ErrUnauthorized
	}
	var t d.Task
	err := s.store.WithinTx(ctx, func(tx ports.Tx) error {
		var err error
		t, err = tx.Lock(ctx, owner, id)
		if err != nil {
			return err
		}
		prev, version := t.Status, t.Version
		next, kind := d.Cancelled, "TaskCancelled"
		switch prev {
		case d.Pending:
		case d.Running:
			next, kind = d.CancelRequested, "TaskCancelRequested"
		case d.CancelRequested, d.Succeeded, d.Cancelled, d.Failed:
			return nil
		default:
			return d.ErrTaskStateConflict
		}
		if err = t.Transition(next, s.now()); err != nil {
			return err
		}
		if err = tx.Update(ctx, t, prev, version); err != nil {
			return err
		}
		return publish(ctx, tx, t, kind)
	})
	if err != nil {
		return d.Task{}, err
	}
	return t, nil
}

type Page struct {
	Tasks []d.Task `json:"tasks"`
	Next  string   `json:"next_cursor,omitempty"`
}

func (s *Service) List(ctx context.Context, owner string, status d.TaskStatus, cursor string, limit int) (Page, error) {
	if !valid(owner, 64) {
		return Page{}, d.ErrUnauthorized
	}
	if limit < 1 || limit > 100 || status != "" && !status.Valid() {
		return Page{}, d.ErrInvalidTaskInput
	}
	var before *ports.Cursor
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &before) != nil || before == nil || before.CreatedAt.IsZero() || len(before.ID) != 36 {
			return Page{}, d.ErrInvalidTaskInput
		}
	}
	tasks, err := s.store.List(ctx, owner, status, before, limit+1)
	if err != nil {
		return Page{}, err
	}
	page := Page{Tasks: tasks}
	if len(tasks) > limit {
		last := tasks[limit-1]
		page.Tasks = tasks[:limit]
		raw, err := json.Marshal(ports.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
		if err != nil {
			return Page{}, err
		}
		page.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	return page, nil
}

func (s *Service) Get(ctx context.Context, owner, id string) (d.Task, error) {
	if !valid(owner, 64) {
		return d.Task{}, d.ErrUnauthorized
	}
	return s.store.Get(ctx, owner, id)
}

func (s *Service) Events(ctx context.Context, owner, id string, after uint64, limit int) ([]d.TaskEvent, error) {
	if limit < 1 || limit > 100 {
		return nil, d.ErrInvalidTaskInput
	}
	if !valid(owner, 64) {
		return nil, d.ErrUnauthorized
	}
	if err := s.store.CheckOwner(ctx, owner, id); err != nil {
		return nil, err
	}
	return s.store.Events(ctx, owner, id, after, limit)
}

func (s *Service) Attempts(ctx context.Context, owner, id string) ([]d.Attempt, error) {
	if !valid(owner, 64) {
		return nil, d.ErrUnauthorized
	}
	if err := s.store.CheckOwner(ctx, owner, id); err != nil {
		return nil, err
	}
	return s.store.Attempts(ctx, owner, id)
}
