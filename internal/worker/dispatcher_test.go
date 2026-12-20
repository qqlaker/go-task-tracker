package worker

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"task-tracker/internal/domain"
)

func TestDispatcherDrainsBufferedEvents(t *testing.T) {
	events := make(chan domain.Event, 2)
	pub := NewPublisher(events)
	pub.Publish(t.Context(), domain.Event{Type: domain.EventTaskCreated, TaskID: 1})
	pub.Publish(t.Context(), domain.Event{Type: domain.EventTaskStatusChanged, TaskID: 1, Status: domain.StatusInProgress})
	close(events)

	var log bytes.Buffer
	dispatcher := NewDispatcher(events, slog.New(slog.NewTextHandler(&log, nil)))
	require.NoError(t, dispatcher.Run())
	require.Equal(t, 2, strings.Count(log.String(), "event dispatched"))
	require.Contains(t, log.String(), "type=task.created task_id=1")
	require.Contains(t, log.String(), "type=task.status_changed task_id=1 status=in_progress")
}

func TestPublishStopsWhenContextCanceled(t *testing.T) {
	events := make(chan domain.Event)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		NewPublisher(events).Publish(ctx, domain.Event{})
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher is blocked with no receiver after cancellation")
	}
}
