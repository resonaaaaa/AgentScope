package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type Config struct {
	RuntimeURL, Token string
	Concurrency       int
	ShutdownGrace     time.Duration
	Registry          *Registry
	Recorder          as.Recorder
}

type worker struct {
	base, token string
	client      *http.Client
	grace       time.Duration
	registry    *Registry
	recorder    as.Recorder
}

// Run borrows the recorder. Cancellation stops polling and begins graceful drain.
func Run(ctx context.Context, c Config) error {
	if c.Registry == nil || c.Recorder == nil || c.Token == "" || c.RuntimeURL == "" || c.Concurrency < 1 || c.Concurrency > 1024 || c.ShutdownGrace < 0 {
		return errors.New("invalid worker configuration")
	}
	w := worker{base: strings.TrimRight(c.RuntimeURL, "/") + "/v1/worker/", token: c.Token, registry: c.Registry, recorder: c.Recorder, grace: c.ShutdownGrace,
		client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return w.run(ctx, d.Registration{MaxConcurrency: c.Concurrency, Capabilities: c.Registry.freeze()})
}

func (w worker) post(ctx context.Context, path, key string, body, out any) (int, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.base+path, &buf)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	telemetry.Inject(ctx, req.Header)
	res, err := w.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == 204 {
		return 204, nil
	}
	if res.StatusCode != 200 {
		var response struct {
			Error string `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&response)
		for _, kind := range []error{d.ErrCheckpointCorrupt, d.ErrEffectCorrupt, d.ErrCheckpointNotFound, d.ErrIdempotencyConflict} {
			if response.Error == kind.Error() {
				return res.StatusCode, kind
			}
		}
		if response.Error == d.ErrTaskStateConflict.Error() {
			return res.StatusCode, d.ErrTaskStateConflict
		}
		if response.Error == d.ErrLeaseLost.Error() {
			return res.StatusCode, d.ErrLeaseLost
		}
		return res.StatusCode, fmt.Errorf("%s: HTTP %d", path, res.StatusCode)
	}
	if out != nil {
		err = json.NewDecoder(res.Body).Decode(out)
	}
	return 200, err
}

func (w worker) run(ctx context.Context, reg d.Registration) error {
	if _, err := w.post(ctx, "register", "", reg, nil); err != nil {
		return err
	}
	telemetry.Active(ctx, "worker.active", 1)
	defer telemetry.Active(ctx, "worker.active", -1)
	active, stop := context.WithCancel(context.WithoutCancel(ctx))
	slots, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range reg.MaxConcurrency {
		wg.Go(func() { w.poll(slots, active) })
	}
	defer func() {
		cancel()
		timer := time.AfterFunc(w.grace, stop)
		defer timer.Stop()
		defer stop()
		_, err := w.post(context.Background(), "drain", "", nil, nil)
		if err != nil {
			log.Print(err)
		}
		wg.Wait()
	}()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			var state d.Worker
			status, err := w.post(ctx, "heartbeat", "", nil, &state)
			if status >= 400 && status < 500 {
				return err
			}
			if err != nil {
				log.Print(err)
				continue
			}
			if state.Status == d.Draining {
				return nil
			}
			if state.Status != d.Active {
				return errors.New("worker unavailable")
			}
		}
	}
}

func (w worker) poll(ctx, active context.Context) {
	key := d.NewID()
	for ctx.Err() == nil {
		var a d.Assignment
		status, err := w.post(ctx, "claims", key, nil, &a)
		// Keep the key across ambiguous transport errors, including truncated responses.
		if err == nil || status == 409 {
			key = d.NewID()
		}
		if err == nil && status == 200 {
			w.execute(active, a)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
