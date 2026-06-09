package domain

import "time"

type EventType string

const (
	EventTaskCreated       EventType = "task.created"
	EventTaskStatusChanged EventType = "task.status_changed"
)

type Event struct {
	Type   EventType
	TaskID TaskID
	Status Status
	At     time.Time
}
