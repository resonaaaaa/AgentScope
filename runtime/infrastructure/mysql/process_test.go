package mysql

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	api "github.com/resonaaaaa/AgentScope/runtime/transport/http"
	sdkdb "github.com/resonaaaaa/AgentScope/storage/mysql"
	"go.opentelemetry.io/otel"
)

// TestWorkerProcesses drops the first committed claim response, then kills the
// holder without draining. The second process must wait for actual DB expiry.
func TestWorkerProcesses(t *testing.T) {
	db := schedulerDB(t)
	collector, endpoint := newCollector(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
	t.Setenv("OTEL_SDK_DISABLED", "false")
	defer telemetry.Configure(t.Context(), "runtime-test")()
	registration, err := db.ObserveBacklog()
	must(t, err)
	defer registration.Unregister()
	hub := new(application.Hub)
	dispatch, cancelDispatch := context.WithCancel(t.Context())
	dispatchDone := make(chan struct{})
	go func() { defer close(dispatchDone); (&application.Dispatcher{Store: db, Publisher: hub}).Run(dispatch) }()
	defer func() { cancelDispatch(); <-dispatchDone }()
	bin := filepath.Join(t.TempDir(), "worker.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../../cmd/agentscope-worker")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	svc := application.New(db)
	scheduler := application.NewScheduler(db)
	tokens := map[string]string{"one": d.NewID(), "two": d.NewID()}
	handler := api.WithWorkers(api.NewWithHub(svc, map[string]string{"owner": "team"}, hub), scheduler, tokens)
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
	var completions atomic.Int32
	var dropComplete atomic.Bool
	saved := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/checkpoints/save") {
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, r)
			if out.Code == 200 {
				saved <- struct{}{}
				// Kill the worker after commit but before it can see the response.
				<-r.Context().Done()
				return
			}
			w.WriteHeader(out.Code)
			return
		}
		if dropComplete.Load() && strings.HasSuffix(r.URL.Path, "/complete") {
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, r)
			if out.Code == 204 && completions.Add(1) == 1 {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(out.Code)
			return
		}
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
	dsn := os.Getenv("AGENTSCOPE_RUNTIME_TEST_DSN")
	must(t, sdkdb.MigrateUp(ctx, dsn))
	records, err := sdkdb.Open(ctx, dsn)
	must(t, err)
	defer records.Close()
	agent := "echo"
	submitted, submission := otel.Tracer("test").Start(ctx, "submit")
	task, _, e := svc.Create(submitted, "team", "", d.Definition{AgentType: agent, AgentVersion: "1", Input: []byte(`{"done":true}`), Config: []byte(`{"checkpoint":true,"delay_ms":90000}`)})
	must(t, e)
	submission.End()
	procs := map[string]*exec.Cmd{}
	defer func() {
		for _, p := range procs {
			p.Process.Kill()
			p.Wait()
		}
	}()
	for token, id := range tokens {
		p := exec.CommandContext(ctx, bin, "-runtime", srv.URL)
		p.Env = []string{"OTEL_EXPORTER_OTLP_ENDPOINT=" + endpoint, "AGENTSCOPE_WORKER_TOKEN=" + token, "AGENTSCOPE_RECORDING_DSN=" + dsn}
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
			if len(a) == n && (a[n-1].Status == "running" || a[n-1].Status == "succeeded") && a[n-1].RunID != nil {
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
	select {
	case <-saved:
	case <-time.After(10 * time.Second):
		t.Fatal("checkpoint commit missing")
	}
	points, err := svc.Checkpoints(ctx, "team", task.ID, 0, 10)
	must(t, err)
	if len(points) != 1 || points[0].AttemptID != a.ID {
		t.Fatal(points)
	}
	events, err := records.Snapshot(ctx, *a.RunID)
	must(t, err)
	if len(events) == 0 || events[0].Kind != as.EventRunStarted {
		t.Fatal("missing recording")
	}
	holder := procs[*a.WorkerID]
	must(t, holder.Process.Kill())
	holder.Wait()
	delete(procs, *a.WorkerID)
	// Restart background scheduling with a new connection pool and no local state.
	stop()
	stop = startScans(application.NewScheduler(schedulerDB(t)))
	b := wait(2)
	if *b.RunID == *a.RunID || *b.WorkerID == *a.WorkerID || b.FencingToken <= a.FencingToken || b.CreatedAt.Before(a.CreatedAt.Add(d.LeaseTTL)) {
		t.Fatal("invalid takeover", a, b)
	}
	resumedAttempt := b.ID
	if b.ResumeCheckpointID != points[0].ID {
		t.Fatal("missing source", b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		result, err := svc.Result(ctx, "team", task.ID)
		if err == nil {
			if string(result.Result) != `{"done":true}` || result.AttemptID != b.ID {
				t.Fatal(result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("resume failed", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	resumed, err := records.Snapshot(ctx, *b.RunID)
	must(t, err)
	if len(resumed) != 2 || resumed[0].Sequence != 1 || !strings.Contains(string(resumed[0].Payload), points[0].ID) || resumed[1].Kind != as.EventRunFinished {
		t.Fatal("repeated work or missing recovery metadata", resumed)
	}
	// Preserve the cancellation scenario on a fresh attempt without a checkpoint.
	task, _, e = svc.Create(ctx, "team", "", d.Definition{AgentType: agent, AgentVersion: "1", Input: []byte("{}"), Config: []byte(`{"delay_ms":90000}`)})
	must(t, e)
	b = wait(1)
	_, e = svc.Cancel(ctx, "team", task.ID)
	must(t, e)
	// Cancellation is observed by the surviving worker on its next renewal.
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		current, err := svc.Get(ctx, "team", task.ID)
		must(t, err)
		if current.Status == d.Cancelled {
			completed, err := records.Snapshot(ctx, *b.RunID)
			must(t, err)
			if len(completed) == 0 || completed[len(completed)-1].Kind != as.EventRunFinished || !strings.Contains(string(completed[len(completed)-1].Payload), "cancelled") {
				t.Fatal("cancelled run missing")
			}
			events, err = records.Snapshot(ctx, *a.RunID)
			must(t, err)
			if len(events) == 0 || events[len(events)-1].Kind == as.EventRunFinished {
				t.Fatal("lost recording")
			}
			dropComplete.Store(true)
			checkExecution(t, srv.URL, svc, records, &completions)
			var previous string
			must(t, db.db.QueryRow("SELECT SUBSTRING(traceparent,4,32) FROM task_attempts WHERE id=?", a.ID).Scan(&previous))
			collector.verify(t, resumedAttempt, previous)
			// An OTLP outage must not fail SDK recording, result submission, or SSE.
			collector.reject.Store(true)
			// Exporters batch asynchronously. Establish the outage before starting work.
			select {
			case <-collector.rejected:
			case <-time.After(10 * time.Second):
				t.Fatal("no exporter rejection observed")
			}
			completions.Store(0)
			checkExecution(t, srv.URL, svc, records, &completions)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("worker did not release after cancellation")
}

func checkExecution(t *testing.T, url string, svc *application.Service, records *sdkdb.Store, completions *atomic.Int32) {
	ctx := t.Context()
	request := func(method, path, body string, dst any) int {
		t.Helper()
		r, e := http.NewRequestWithContext(ctx, method, url+"/v1/tasks"+path, strings.NewReader(body))
		must(t, e)
		r.Header.Set("Authorization", "Bearer owner")
		r.Header.Set("traceparent", "00-1234567890abcdef1234567890abcdef-0123456789abcdef-01")
		res, e := http.DefaultClient.Do(r)
		must(t, e)
		defer res.Body.Close()
		if res.StatusCode < 300 {
			must(t, json.NewDecoder(res.Body).Decode(dst))
		}
		return res.StatusCode
	}
	var task d.Task
	if request("POST", "", `{"agent_type":"echo","agent_version":"1","input":{"n":9007199254740993}}`, &task) != 201 {
		t.Fatal("create")
	}
	var result d.TaskResult
	end := time.Now().Add(12 * time.Second)
	for time.Now().Before(end) && completions.Load() < 2 {
		time.Sleep(100 * time.Millisecond)
	}
	if request("GET", "/"+task.ID+"/result", "", &result) != 200 || string(result.Result) != `{"n":9007199254740993}` || completions.Load() < 2 {
		t.Fatal("result replay", result, completions.Load())
	}
	a, err := svc.Attempts(ctx, "team", task.ID)
	must(t, err)
	if len(a) != 1 || a[0].Status != "succeeded" || a[0].ID != result.AttemptID || a[0].RunID == nil {
		t.Fatal(a)
	}
	streamReq, err := http.NewRequestWithContext(ctx, "GET", url+"/v1/tasks/"+task.ID+"/events/stream", nil)
	must(t, err)
	streamReq.Header.Set("Authorization", "Bearer owner")
	streamRes, err := http.DefaultClient.Do(streamReq)
	must(t, err)
	body, err := io.ReadAll(streamRes.Body)
	streamRes.Body.Close()
	must(t, err)
	if !strings.Contains(string(body), "event: TaskSucceeded") {
		t.Fatal("missing SSE result")
	}
	events, err := records.Snapshot(ctx, *a[0].RunID)
	must(t, err)
	want := []string{as.EventRunStarted, as.EventModelCallStarted, as.EventModelCallFinished, as.EventToolCallStarted, as.EventToolCallFinished, as.EventRunFinished}
	if len(events) != len(want) {
		t.Fatal("record count", len(events))
	}
	for i, kind := range want {
		if events[i].Kind != kind {
			t.Fatal(i, events[i].Kind)
		}
	}

	views, err := as.ReadEvents(*a[0].RunID, events)
	must(t, err)
	opts := *views[0].Options
	if opts.Input == nil || opts.Input.Type != "json" || string(opts.Input.Data) != string(result.Result) || opts.AgentType != "echo" || opts.AgentVersion != "1" {
		t.Fatal("incomplete task evidence")
	}
	opts.StrictReplay = true
	opts.ReplaySourceRunID = *a[0].RunID
	offline, err := as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: records})
	must(t, err)
	replay, err := offline.StartRun(ctx, opts)
	must(t, err)
	modelReq := as.ModelRequest{Model: "local-echo", Messages: []as.Message{{Role: as.RoleUser, Content: string(opts.Input.Data)}}}
	resp, ref, err := replay.ModelCall(ctx, modelReq, nil, as.ModelCallOptions{InvocationKey: "plan"})
	must(t, err)
	answer, err := replay.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], nil)
	must(t, err)
	if string(answer.Result.Output) != string(result.Result) {
		t.Fatal("offline answer changed")
	}
	must(t, replay.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence(answer.Result.Output)}))
	must(t, offline.Close())
}
