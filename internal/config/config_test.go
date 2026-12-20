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
	require.Equal(t, Config{
		Addr:            ":9090",
		DatabaseURL:     "postgres://localhost/test",
		ShutdownTimeout: 750 * time.Millisecond,
		EventBuffer:     0,
	}, Load())
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APP_ADDR", "")
	t.Setenv("DATABASE_URL", "")
	for _, tt := range []struct{ timeout, buffer string }{
		{"", ""}, {"bad", "bad"}, {"-1s", "-1"}, {"0s", "65537"},
	} {
		t.Setenv("SHUTDOWN_TIMEOUT", tt.timeout)
		t.Setenv("EVENT_BUFFER", tt.buffer)
		cfg := Load()
		require.Equal(t, ":8080", cfg.Addr)
		require.NotEmpty(t, cfg.DatabaseURL)
		require.Equal(t, 10*time.Second, cfg.ShutdownTimeout)
		require.Equal(t, 64, cfg.EventBuffer)
	}
}
