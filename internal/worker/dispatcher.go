package worker

import (
	"context"
	"log/slog"

	"task-tracker/internal/domain"
)

type Publisher struct {
	ch chan<- domain.Event
}

func NewPublisher(ch chan<- domain.Event) *Publisher {
	return &Publisher{ch: ch}
}

func (p *Publisher) Publish(ctx context.Context, e domain.Event) {
	select {
	case p.ch <- e:
	case <-ctx.Done():
	}
}

type Dispatcher struct {
	events <-chan domain.Event
	log    *slog.Logger
}

func NewDispatcher(events <-chan domain.Event, log *slog.Logger) *Dispatcher {
	return &Dispatcher{events: events, log: log}
}

func (d *Dispatcher) Run() error {
	for e := range d.events {
		d.log.Info("event dispatched",
			"type", string(e.Type),
			"task_id", int64(e.TaskID),
			"status", string(e.Status),
		)
	}
	return nil
}
