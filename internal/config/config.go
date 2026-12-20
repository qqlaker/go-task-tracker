package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	Addr            string
	DatabaseURL     string
	ShutdownTimeout time.Duration
	EventBuffer     int
}

func Load() Config {
	return Config{
		Addr:            env("APP_ADDR", ":8080"),
		DatabaseURL:     env("DATABASE_URL", "postgres://tasktracker:tasktracker@localhost:5432/tasktracker?sslmode=disable"),
		ShutdownTimeout: envDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
		EventBuffer:     eventBuffer(),
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

func eventBuffer() int {
	n, err := strconv.Atoi(os.Getenv("EVENT_BUFFER"))
	if err != nil || n < 0 || n > 65536 {
		return 64
	}
	return n
}
