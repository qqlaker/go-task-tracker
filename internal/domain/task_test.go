package domain

import "testing"

func TestStatusValid(t *testing.T) {
	tests := []struct {
		status Status
		want   bool
	}{
		{StatusTodo, true},
		{StatusInProgress, true},
		{StatusDone, true},
		{"", false},
		{"archived", false},
	}
	for _, tt := range tests {
		if got := tt.status.Valid(); got != tt.want {
			t.Errorf("Status(%q).Valid() = %v, want %v", tt.status, got, tt.want)
		}
	}
}

func TestCanTransitionTo(t *testing.T) {
	tests := []struct {
		name string
		from Status
		to   Status
		want bool
	}{
		{"todo to in_progress", StatusTodo, StatusInProgress, true},
		{"todo to done", StatusTodo, StatusDone, false},
		{"todo to todo", StatusTodo, StatusTodo, false},
		{"in_progress to done", StatusInProgress, StatusDone, true},
		{"in_progress to todo", StatusInProgress, StatusTodo, true},
		{"in_progress to in_progress", StatusInProgress, StatusInProgress, false},
		{"done to todo", StatusDone, StatusTodo, false},
		{"done to in_progress", StatusDone, StatusInProgress, false},
		{"done to done", StatusDone, StatusDone, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.from.CanTransitionTo(tt.to); got != tt.want {
				t.Errorf("%s.CanTransitionTo(%s) = %v, want %v", tt.from, tt.to, got, tt.want)
			}
		})
	}
}
