package domain

import (
	"regexp"
	"testing"
	"time"
)

func TestTransitions(t *testing.T) {
	allowed := map[TaskStatus]map[TaskStatus]bool{
		Pending: {Running: true, Cancelled: true}, Running: {Pending: true, Succeeded: true, Failed: true, CancelRequested: true}, CancelRequested: {Cancelled: true, Succeeded: true, Failed: true},
	}
	now := time.Now()
	for _, from := range []TaskStatus{Pending, Running, CancelRequested, Cancelled, Succeeded, Failed, "invalid"} {
		for _, to := range []TaskStatus{Pending, Running, CancelRequested, Cancelled, Succeeded, Failed, "invalid"} {
			v := Task{Status: from, Version: 7}
			err := v.Transition(to, now)
			if allowed[from][to] {
				if err != nil || v.Status != to || v.Version != 8 || v.UpdatedAt != now || (v.FinishedAt != nil) != (to == Succeeded || to == Failed || to == Cancelled) {
					t.Fatal(from, to, err)
				}
			} else if err != ErrTaskStateConflict || v.Version != 7 || v.Status != from {
				t.Fatal(from, to)
			}
		}
	}
}

func TestID(t *testing.T) {
	if ok, _ := regexp.MatchString("^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$", NewID()); !ok {
		t.Fatal("UUIDv7")
	}
}
