package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"task-tracker/internal/config"
	"task-tracker/internal/kafka"
	"task-tracker/internal/repository/postgres"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, config.Load(), log)
	stop()
	if err != nil {
		log.Error("event worker stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := postgres.Open(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	return kafka.Run(ctx, cfg, postgres.NewTaskRepo(db), log)
}
