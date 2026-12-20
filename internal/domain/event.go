package domain

import "time"

type EventType string

const (
	EventTaskCreated       EventType = "task.created"
	EventTaskStatusChanged EventType = "task.status_changed"
)

type Event struct {
	ID     int64     `json:"event_id"`
	Type   EventType `json:"type"`
	TaskID TaskID    `json:"task_id"`
	Status Status    `json:"status"`
	At     time.Time `json:"occurred_at"`
}

func (e Event) Valid() bool {
	if e.ID <= 0 || e.TaskID <= 0 || e.At.IsZero() || !e.Status.Valid() {
		return false
	}
	return e.Type == EventTaskStatusChanged || (e.Type == EventTaskCreated && e.Status == StatusTodo)
}
