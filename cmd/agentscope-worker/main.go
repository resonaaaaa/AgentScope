// Command agentscope-worker exercises the scheduling protocol without executing agents.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type worker struct {
	base, token string
	client      *http.Client
}

func main() {
	addr := flag.String("runtime", "http://127.0.0.1:8080", "Runtime base URL")
	var c d.WorkerCapability
	flag.StringVar(&c.AgentType, "agent-type", "", "supported agent type")
	flag.StringVar(&c.AgentVersion, "agent-version", "1", "agent version")
	flag.StringVar(&c.SchemaVersion, "schema-version", "1", "schema version")
	n := flag.Int("concurrency", 1, "maximum active leases")
	flag.Parse()
	w := worker{strings.TrimRight(*addr, "/") + "/v1/worker/", os.Getenv("AGENTSCOPE_WORKER_TOKEN"), &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if w.token == "" || c.AgentType == "" {
		log.Fatal("AGENTSCOPE_WORKER_TOKEN and -agent-type required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := w.run(ctx, d.Registration{MaxConcurrency: *n, Capabilities: []d.WorkerCapability{c}}); err != nil {
		log.Fatal(err)
	}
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
	res, err := w.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == 204 {
		return 204, nil
	}
	if res.StatusCode != 200 {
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
	slots, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range reg.MaxConcurrency {
		wg.Go(func() { w.poll(slots) })
	}
	defer func() {
		cancel()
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

func (w worker) poll(ctx context.Context) {
	key := d.NewID()
	for ctx.Err() == nil {
		var a d.Assignment
		status, err := w.post(ctx, "claims", key, nil, &a)
		// Keep the key across ambiguous transport errors, including truncated responses.
		if err == nil || status == 409 {
			key = d.NewID()
		}
		if err == nil && status == 200 {
			w.hold(ctx, a.Lease)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (w worker) hold(ctx context.Context, l d.Lease) {
	path := "attempts/" + l.AttemptID + "/"
	token := map[string]uint64{"fencing_token": l.FencingToken}
	defer func() {
		_, err := w.post(context.Background(), path+"release", "", token, nil)
		if err != nil {
			log.Print(err)
		}
	}()
	if _, err := w.post(ctx, path+"start", "", token, nil); err != nil {
		return
	}
	log.Printf("holding task %s attempt %s", l.TaskID, l.AttemptID)
	ticker := time.NewTicker(d.LeaseTTL / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := w.post(ctx, path+"renew", "", token, nil); err != nil {
				return
			}
		}
	}
}
