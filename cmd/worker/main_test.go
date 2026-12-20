package main

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"task-tracker/internal/config"
)

func TestWorkerCanceledBeforeStart(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	cfg := config.Config{
		DatabaseURL:     "postgres://127.0.0.1:1/test?sslmode=disable",
		ShutdownTimeout: time.Second,
		Kafka:           config.Kafka{Brokers: []string{"127.0.0.1:1"}, Topic: "test", Group: "test"},
	}
	require.NoError(t, run(ctx, cfg, slog.Default()))
}
