package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

const streamRoute = "GET /v1/tasks/{id}/events/stream"

func stream(service *application.Service, hub *application.Hub) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		owner, id := ctx.Value(identityKey{}).(string), r.PathValue("id")
		values := r.Header.Values("Last-Event-ID")
		reconnect := len(values) > 0
		if !reconnect {
			values = r.URL.Query()["after"]
		}
		var cursor uint64
		if len(values) > 0 {
			n, err := strconv.ParseUint(values[0], 10, 64)
			if err != nil || len(values) != 1 {
				fail(w, d.ErrInvalidTaskInput)
				return
			}
			cursor = n
		}
		wake, unsubscribe := hub.Subscribe(id)
		defer unsubscribe()
		// Subscribe before the first read. A terminal task at this point has a
		// complete history. A later transition will appear as a terminal event.
		initial, cancel := context.WithTimeout(ctx, 10*time.Second)
		task, err := service.Get(initial, owner, id)
		cancel()
		if err != nil {
			fail(w, err)
			return
		}
		terminal := task.Status == d.Succeeded || task.Status == d.Cancelled || task.Status == d.Failed
		ctrl := http.NewResponseController(w)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		write := func(body string) bool {
			ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second))
			defer ctrl.SetWriteDeadline(time.Time{})
			_, err := fmt.Fprint(w, body)
			if err == nil {
				err = ctrl.Flush()
			}
			if err != nil && ctx.Err() == nil {
				telemetry.Add(ctx, "sse.slow_consumers", 1)
			}
			return err == nil
		}
		if !write(": connected\n\n") {
			return
		}
		telemetry.Active(ctx, "sse.active", 1)
		defer telemetry.Active(ctx, "sse.active", -1)
		defer telemetry.Duration(ctx, "sse.duration", time.Now())
		if reconnect {
			telemetry.Add(ctx, "sse.reconnects", 1)
		}
		poll := time.NewTicker(time.Second)
		heartbeat := time.NewTicker(15 * time.Second)
		defer poll.Stop()
		defer heartbeat.Stop()
		history := true
		for ctx.Err() == nil {
			read, cancel := context.WithTimeout(ctx, 10*time.Second)
			batch, err := service.Events(read, owner, id, cursor, 64)
			cancel()
			if err != nil {
				return
			}
			for _, e := range batch {
				raw, err := json.Marshal(e)
				if err != nil || !write(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", e.Sequence, e.Type, raw)) {
					return
				}
				cursor = e.Sequence
				telemetry.Add(ctx, "sse.events", 1)
				if history {
					telemetry.Add(ctx, "sse.backfilled", 1)
				}
				switch e.Type {
				case "TaskSucceeded", "TaskFailed", "TaskCancelled":
					return
				}
			}
			if len(batch) == 64 {
				continue
			}
			if terminal {
				return
			}
			history = false
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-poll.C:
			case <-heartbeat.C:
				if !write(": heartbeat\n\n") {
					return
				}
			}
		}
	}
}

func WithHealth(api http.Handler, ready func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", api)
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if ready(ctx) != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	})
	return mux
}
