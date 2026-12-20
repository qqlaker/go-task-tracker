package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr            string
	DatabaseURL     string
	ShutdownTimeout time.Duration
	Kafka           Kafka
}

type Kafka struct {
	Brokers   []string
	Topic     string
	Group     string
	Workers   int
	BatchSize int
}

func Load() Config {
	return Config{
		Addr:            env("APP_ADDR", ":8080"),
		DatabaseURL:     env("DATABASE_URL", "postgres://tasktracker:tasktracker@localhost:5432/tasktracker?sslmode=disable"),
		ShutdownTimeout: envDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
		Kafka: Kafka{
			Brokers:   strings.Split(env("KAFKA_BROKERS", "localhost:9092"), ","),
			Topic:     env("KAFKA_TOPIC", "task-events"),
			Group:     env("KAFKA_GROUP", "task-history"),
			Workers:   envInt("EVENT_WORKERS", 4, 1, 64),
			BatchSize: max(1, envInt("EVENT_BUFFER", 64, 0, 65536)),
		},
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

func envInt(key string, def, lower, upper int) int {
	n, err := strconv.Atoi(os.Getenv(key))
	if err != nil || n < lower || n > upper {
		return def
	}
	return n
}
