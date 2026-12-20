package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	t.Setenv("APP_ADDR", ":9090")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("SHUTDOWN_TIMEOUT", "750ms")
	t.Setenv("EVENT_BUFFER", "0")
	t.Setenv("EVENT_WORKERS", "8")
	t.Setenv("KAFKA_BROKERS", "one:9092,two:9092")
	t.Setenv("KAFKA_TOPIC", "events")
	t.Setenv("KAFKA_GROUP", "test")
	require.Equal(t, Config{
		Addr:            ":9090",
		DatabaseURL:     "postgres://localhost/test",
		ShutdownTimeout: 750 * time.Millisecond,
		Kafka: Kafka{
			Brokers: []string{"one:9092", "two:9092"}, Topic: "events", Group: "test",
			Workers: 8, BatchSize: 1,
		},
	}, Load())
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APP_ADDR", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("KAFKA_BROKERS", "")
	t.Setenv("KAFKA_TOPIC", "")
	t.Setenv("KAFKA_GROUP", "")
	for _, tt := range []struct{ timeout, buffer, workers string }{
		{"", "", ""}, {"bad", "bad", "bad"}, {"-1s", "-1", "0"}, {"0s", "65537", "65"},
	} {
		t.Setenv("SHUTDOWN_TIMEOUT", tt.timeout)
		t.Setenv("EVENT_BUFFER", tt.buffer)
		t.Setenv("EVENT_WORKERS", tt.workers)
		cfg := Load()
		require.Equal(t, ":8080", cfg.Addr)
		require.NotEmpty(t, cfg.DatabaseURL)
		require.Equal(t, 10*time.Second, cfg.ShutdownTimeout)
		require.Equal(t, Kafka{
			Brokers: []string{"localhost:9092"}, Topic: "task-events", Group: "task-history",
			Workers: 4, BatchSize: 64,
		}, cfg.Kafka)
	}
}
