package application

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

func TestDefinitionHash(t *testing.T) {
	req := d.Definition{AgentType: "agent", AgentVersion: "v1", Input: []byte(`{"a":1,"b":9007199254740993}`)}
	frozen, h, err := freeze(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Input[0] = 'x'
	if frozen.Input[0] != '{' || frozen.Policy.MaxAttempts != 3 || frozen.SchemaVersion != "1" {
		t.Fatal("ownership or defaults")
	}
	req.Input = []byte(`{ "b":9007199254740993,"a":1 }`)
	_, h2, err := freeze(req)
	if err != nil || h != h2 {
		t.Fatal(err)
	}
	req.Input = []byte(`{"a":1,"b":9007199254740992}`)
	_, h2, err = freeze(req)
	if err != nil || h == h2 {
		t.Fatal("number precision")
	}
	for _, s := range []string{"", "null", `{"x":1,"x":2}`} {
		req.Input = []byte(s)
		if _, _, err = freeze(req); err != d.ErrInvalidTaskInput {
			t.Fatal(s)
		}
	}
}

type spy struct {
	ports.Store
	ports.Tx
	calls    []string
	existing d.IdempotencyRecord
}

func (s *spy) WithinTx(ctx context.Context, fn func(ports.Tx) error) error {
	s.calls = append(s.calls, "begin")
	err := fn(s)
	if err == nil {
		s.calls = append(s.calls, "commit")
	}
	return err
}

func (s *spy) Reserve(ctx context.Context, r d.IdempotencyRecord) (d.IdempotencyRecord, error) {
	s.calls = append(s.calls, "reserve")
	if s.existing.Key != "" {
		return s.existing, nil
	}
	s.existing = r
	return r, nil
}

func (s *spy) Insert(context.Context, d.Task) error { s.calls = append(s.calls, "task"); return nil }

func (s *spy) Append(context.Context, d.TaskEvent) error {
	s.calls = append(s.calls, "event")
	return nil
}

func (s *spy) Enqueue(context.Context, d.TaskEvent) error {
	s.calls = append(s.calls, "outbox")
	return nil
}

func TestCreationOrder(t *testing.T) {
	db := new(spy)
	svc := New(db)
	req := d.Definition{AgentType: "agent", AgentVersion: "1", Input: []byte("{}")}
	if _, _, err := svc.Create(t.Context(), "owner", "key", req); err != nil || !reflect.DeepEqual(db.calls, []string{"begin", "reserve", "task", "event", "outbox", "commit"}) {
		t.Fatal(db.calls, err)
	}
	req.AgentVersion = "2"
	if _, _, err := svc.Create(t.Context(), "owner", "key", req); !errors.Is(err, d.ErrIdempotencyConflict) {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	req.Policy.Deadline = &past
	if _, _, err := svc.Create(t.Context(), "owner", "", req); err != d.ErrInvalidTaskInput {
		t.Fatal(err)
	}
}
