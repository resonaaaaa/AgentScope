package httpapi

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestErrorContract(t *testing.T) {
	for kind, status := range map[error]int{d.ErrUnauthorized: 401, d.ErrForbidden: 403, d.ErrTaskNotFound: 404, d.ErrInvalidTaskInput: 400, d.ErrTaskStateConflict: 409, d.ErrIdempotencyConflict: 409, d.ErrStorageUnavailable: 503, d.ErrInternal: 500} {
		w := httptest.NewRecorder()
		fail(w, errors.Join(kind, errors.New("SECRET")))
		if w.Code != status || strings.Contains(w.Body.String(), "SECRET") {
			t.Fatal(kind)
		}
	}
}

func TestInvalidDTO(t *testing.T) {
	h := New(application.New(nil), map[string]string{"key": "one"})
	for _, body := range []string{`{}`, `{}{}`, `{"input":{"x":1,"x":2}}`, `{"agent_type":"a","agent_version":"1","input":1,"owner_id":"b"}`, `{"agent_type":"a","agent_version":"1","input":1,"execution_policy":{"max_attempts":0}}`} {
		r := httptest.NewRequest("POST", "/v1/tasks", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 || w.Header().Get("X-Request-ID") == "" {
			t.Fatal(w.Code)
		}
	}
}
