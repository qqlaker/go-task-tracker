package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"task-tracker/internal/domain"
)

func TestRunCanceledBeforeDatabasePing(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://127.0.0.1/tasktracker?sslmode=disable")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, run(ctx, slog.Default()), context.Canceled)
}

func TestServeShutdown(t *testing.T) {
	for _, tt := range []struct {
		name    string
		timeout time.Duration
		forced  bool
	}{
		{"graceful", 3 * time.Second, false},
		{"deadline", time.Millisecond, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			events := make(chan domain.Event)
			var log bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&log, nil))
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				stopping := make(chan struct{})
				srv := r.Context().Value(http.ServerContextKey).(*http.Server)
				srv.RegisterOnShutdown(func() { close(stopping) })
				stop()
				<-stopping
				if tt.forced {
					<-r.Context().Done()
				}
				// Even a handler finishing after the deadline must still be able to publish.
				events <- domain.Event{Type: domain.EventTaskCreated, TaskID: 42}
				w.WriteHeader(http.StatusNoContent)
			})

			done := make(chan error, 1)
			go func() { done <- serve(ctx, ln, handler, events, tt.timeout, logger) }()
			client := http.Client{Timeout: 5 * time.Second}
			resp, requestErr := client.Get("http://" + ln.Addr().String())
			if resp != nil {
				resp.Body.Close()
			}
			select {
			case err := <-done:
				if tt.forced {
					require.ErrorIs(t, err, context.DeadlineExceeded)
				} else {
					require.NoError(t, err)
					require.NoError(t, requestErr)
					require.Equal(t, http.StatusNoContent, resp.StatusCode)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("server or worker did not stop")
			}
			require.Contains(t, log.String(), "task_id=42")
			_, open := <-events
			require.False(t, open)
		})
	}
}
