package mysql

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	api "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

// TestWorkerProcesses drops the first committed claim response, then kills the
// holder without draining. The second process must wait for actual DB expiry.
func TestWorkerProcesses(t *testing.T) {
	db := schedulerDB(t)
	bin := filepath.Join(t.TempDir(), "worker.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../../cmd/agentscope-worker")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	svc := application.New(db)
	scheduler := application.NewScheduler(db)
	tokens := map[string]string{"one": d.NewID(), "two": d.NewID()}
	handler := api.WithWorkers(api.New(svc, map[string]string{"owner": "team"}), scheduler, tokens)
	for _, tc := range []struct {
		token, path, body string
		want              int
	}{
		{"owner", "worker/register", "", 401}, {"one", "tasks", "", 401},
		{"one", "worker/register", `{"worker_id":"spoof","max_concurrency":1,"capabilities":[{"agent_type":"a","agent_version":"1","schema_version":"1"}]}`, 400},
		{"one", "worker/claims", "", 400},
	} {
		r := httptest.NewRequest("POST", "/v1/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		if out.Code != tc.want {
			t.Fatal(out.Code, tc)
		}
	}
	var dropped atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/worker/claims" {
			handler.ServeHTTP(w, r)
			return
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		if out.Code == 200 && dropped.CompareAndSwap(false, true) {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(out.Code)
		w.Write(out.Body.Bytes())
	}))
	defer srv.Close()
	ctx := t.Context()
	startScans := func(s *application.Scheduler) func() {
		scans, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.Run(scans) }()
		return func() { cancel(); <-done }
	}
	stop := startScans(scheduler)
	defer func() { stop() }()
	agent := d.NewID()
	task, _, e := svc.Create(ctx, "team", "", d.Definition{AgentType: agent, AgentVersion: "1", Input: []byte("{}")})
	must(t, e)
	procs := map[string]*exec.Cmd{}
	defer func() {
		for _, p := range procs {
			p.Process.Kill()
			p.Wait()
		}
	}()
	for token, id := range tokens {
		p := exec.CommandContext(ctx, bin, "-runtime", srv.URL, "-agent-type", agent)
		p.Env = []string{"AGENTSCOPE_WORKER_TOKEN=" + token}
		p.Stderr = os.Stderr
		must(t, p.Start())
		procs[id] = p
	}
	wait := func(n int) d.Attempt {
		t.Helper()
		end := time.Now().Add(d.LeaseTTL + 15*time.Second)
		for time.Now().Before(end) {
			a, e := svc.Attempts(ctx, "team", task.ID)
			must(t, e)
			if len(a) == n && a[n-1].Status == "running" {
				if n == 2 && a[0].Status != "lost" {
					t.Fatal(a)
				}
				return a[n-1]
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatalf("no running attempt %d", n)
		return d.Attempt{}
	}
	a := wait(1)
	if !dropped.Load() {
		t.Fatal("claim fault missing")
	}
	holder := procs[*a.WorkerID]
	must(t, holder.Process.Kill())
	holder.Wait()
	delete(procs, *a.WorkerID)
	// Restart background scheduling with a new connection pool and no local state.
	stop()
	stop = startScans(application.NewScheduler(schedulerDB(t)))
	b := wait(2)
	if *b.WorkerID == *a.WorkerID || b.FencingToken <= a.FencingToken || b.CreatedAt.Before(a.CreatedAt.Add(d.LeaseTTL)) {
		t.Fatal("invalid takeover", a, b)
	}
	_, e = svc.Cancel(ctx, "team", task.ID)
	must(t, e)
	// Cancellation is observed by the surviving worker on its next renewal.
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		current, err := svc.Get(ctx, "team", task.ID)
		must(t, err)
		if current.Status == d.Cancelled {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("worker did not release after cancellation")
}
