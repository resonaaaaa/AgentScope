package application

import (
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"testing"
)

func TestHubBounded(t *testing.T) {
	var hub Hub
	ch, disconnect := hub.Subscribe("task")
	for range 10000 {
		if err := hub.Publish(t.Context(), d.OutboxEvent{TaskEvent: d.TaskEvent{TaskID: "task"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ch) != 1 || cap(ch) != 1 {
		t.Fatal("unbounded notifications")
	}
	disconnect()
	if len(hub.listeners) != 0 {
		t.Fatal("subscription leak")
	}
}
