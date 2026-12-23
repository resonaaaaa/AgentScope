package mysql

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	api "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

type testPublisher func(context.Context, d.OutboxEvent) error

func (f testPublisher) Publish(ctx context.Context, e d.OutboxEvent) error { return f(ctx, e) }

func TestOutboxMySQL(t *testing.T) {
	db, other := schedulerDB(t), schedulerDB(t)
	ctx := t.Context()
	svc := application.New(db)
	owner := d.NewID()
	task, _, err := svc.Create(ctx, owner, "", d.Definition{AgentType: "delivery", AgentVersion: "1", Input: []byte("1")})
	must(t, err)
	_, err = svc.Cancel(ctx, owner, task.ID)
	must(t, err)
	// Prioritize this fixture even when the test database contains older events.
	due := func() {
		t.Helper()
		_, e := db.db.ExecContext(ctx, `UPDATE outbox_events o JOIN task_events e ON e.id=o.event_id SET o.available_at='2000-01-01' WHERE e.task_id=? AND o.status!='delivered'`, task.ID)
		must(t, e)
	}
	due()
	batch, err := db.ClaimEvents(ctx, 1)
	must(t, err)
	if len(batch) != 1 || batch[0].TaskID != task.ID || batch[0].Sequence != 1 {
		t.Fatal(batch)
	}
	first := batch[0]
	// Simulate publication followed by a crash before acknowledgement.
	due()
	batch, err = other.ClaimEvents(ctx, 1)
	must(t, err)
	if len(batch) != 1 || batch[0].ID != first.ID || batch[0].ClaimToken == first.ClaimToken {
		t.Fatal("claim takeover", batch)
	}
	if !errors.Is(db.SettleEvent(ctx, first, true), ErrStaleClaim) {
		t.Fatal("stale acknowledgement")
	}
	must(t, other.SettleEvent(ctx, batch[0], false))
	var backoff int
	must(t, db.db.QueryRow("SELECT TIMESTAMPDIFF(MICROSECOND,claimed_at,available_at) FROM outbox_events WHERE id=?", first.OutboxID).Scan(&backoff))
	if backoff < 2000000 {
		t.Fatal("retry backoff", backoff)
	}
	var mu sync.Mutex
	var got []uint64
	pub := testPublisher(func(_ context.Context, e d.OutboxEvent) error {
		if e.TaskID == task.ID {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, e.Sequence)
			if len(got) <= 3 {
				return errors.New("private publisher failure")
			}
		}
		return nil
	})
	ds := []application.Dispatcher{{Store: db, Publisher: pub}, {Store: other, Publisher: pub}}
	for range 3 {
		due()
		_, err = ds[0].Dispatch(ctx)
		must(t, err)
	}
	var status, reason string
	must(t, db.db.QueryRow("SELECT status,last_error FROM outbox_events WHERE id=?", first.OutboxID).Scan(&status, &reason))
	if status != "failed" || reason != "publish_failed" {
		t.Fatal(status, reason)
	}
	due()
	for range 2 {
		var wg sync.WaitGroup
		for _, dispatcher := range ds {
			wg.Go(func() {
				if _, e := dispatcher.Dispatch(ctx); e != nil {
					t.Error(e)
				}
			})
		}
		wg.Wait()
	}
	if len(got) != 5 || got[0] != 1 || got[1] != 1 || got[2] != 1 || got[3] != 1 || got[4] != 2 {
		t.Fatal("delivery order", got)
	}
	var n int
	must(t, db.db.QueryRow("SELECT COUNT(*) FROM outbox_events o JOIN task_events e ON e.id=o.event_id WHERE e.task_id=? AND o.status='delivered' AND published_at IS NOT NULL", task.ID).Scan(&n))
	if n != 2 {
		t.Fatal(n)
	}
}

func TestStreamMySQL(t *testing.T) {
	db, other := schedulerDB(t), schedulerDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	owner := d.NewID()
	tokens := map[string]string{"owner": owner, "foreign": d.NewID()}
	first := httptest.NewServer(api.New(application.New(db), tokens))
	defer first.Close()
	second := httptest.NewServer(api.New(application.New(other), tokens))
	defer second.Close()
	task, _, err := application.New(db).Create(ctx, owner, "", d.Definition{AgentType: "stream", AgentVersion: "1", Input: []byte("1")})
	must(t, err)
	url := "/v1/tasks/" + task.ID
	request := func(method, target, token, last string, status int) *http.Response {
		t.Helper()
		req, e := http.NewRequestWithContext(ctx, method, target, nil)
		must(t, e)
		req.Header.Set("Authorization", "Bearer "+token)
		if last != "" {
			req.Header.Set("Last-Event-ID", last)
		}
		res, e := http.DefaultClient.Do(req)
		must(t, e)
		if res.StatusCode != status {
			res.Body.Close()
			t.Fatal(target, res.StatusCode)
		}
		return res
	}
	stream := second.URL + url + "/events/stream"
	request("GET", stream, "foreign", "", 404).Body.Close()
	request("GET", stream, "owner", "invalid", 400).Body.Close()
	res := request("GET", stream+"?after=0", "owner", "", 200)
	if res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatal(res.Header)
	}
	scan := bufio.NewScanner(res.Body)
	for scan.Scan() {
		if scan.Text() == "event: TaskCreated" {
			break
		}
	}
	if scan.Text() != "event: TaskCreated" {
		t.Fatal(scan.Err())
	}
	res.Body.Close()
	// No dispatcher or shared hub. Reconnect to the other instance and rely on polling.
	res = request("GET", first.URL+url+"/events/stream?after=0", "owner", "1", 200)
	request("POST", second.URL+url+"/cancel", "owner", "", 200).Body.Close()
	raw, e := io.ReadAll(res.Body)
	res.Body.Close()
	must(t, e)
	if strings.Contains(string(raw), "TaskCreated") || !strings.Contains(string(raw), "id: 2\nevent: TaskCancelled") {
		t.Fatal(string(raw))
	}
	res = request("GET", stream, "owner", "", 200)
	raw, e = io.ReadAll(res.Body)
	res.Body.Close()
	must(t, e)
	if strings.Count(string(raw), "data: ") != 2 {
		t.Fatal(string(raw))
	}
}
