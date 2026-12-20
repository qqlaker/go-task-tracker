package domain

import (
	"testing"
	"time"
)

func TestEventValid(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		event Event
		valid bool
	}{
		{Event{1, EventTaskCreated, 7, StatusTodo, now}, true},
		{Event{2, EventTaskStatusChanged, 7, StatusDone, now}, true},
		{Event{0, EventTaskCreated, 7, StatusTodo, now}, false},
		{Event{1, EventTaskCreated, 0, StatusTodo, now}, false},
		{Event{1, EventTaskCreated, 7, StatusDone, now}, false},
		{Event{1, EventTaskCreated, 7, StatusTodo, time.Time{}}, false},
		{Event{1, EventTaskStatusChanged, 7, "unknown", now}, false},
		{Event{1, "other", 7, StatusTodo, now}, false},
	} {
		if got := tt.event.Valid(); got != tt.valid {
			t.Errorf("%+v.Valid() = %v, want %v", tt.event, got, tt.valid)
		}
	}
}
