package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"task-tracker/internal/config"
	"task-tracker/internal/domain"
	"task-tracker/internal/repository/postgres"
	"task-tracker/internal/service"
	transport "task-tracker/internal/transport/http"
	"task-tracker/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg := config.Load()

	db, err := postgres.Open(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	err = db.PingContext(pingCtx)
	cancelPing()
	if err != nil {
		return err
	}

	events := make(chan domain.Event, cfg.EventBuffer)
	publisher := worker.NewPublisher(events)
	repo := postgres.NewTaskRepo(db)
	svc := service.NewTaskService(repo, publisher)
	handler := transport.NewHandler(svc, db, logger)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	return serve(ctx, ln, transport.NewRouter(handler), events, cfg.ShutdownTimeout, logger)
}

func serve(ctx context.Context, ln net.Listener, handler http.Handler, events chan domain.Event, timeout time.Duration, logger *slog.Logger) error {
	// A stop signal starts graceful shutdown. Only a timeout cancels active requests.
	requests, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	var connections sync.WaitGroup
	srv := &http.Server{
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		BaseContext:  func(net.Listener) context.Context { return requests },
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				connections.Add(1)
			case http.StateClosed, http.StateHijacked:
				connections.Done()
			}
		},
	}

	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		logger.Info("http server started", "addr", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})

	g.Go(worker.NewDispatcher(events, logger).Run)

	g.Go(func() error {
		<-ctx.Done()
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		if err != nil {
			cancelRequests()
			err = errors.Join(err, srv.Close())
		}
		// Close interrupts I/O but does not wait for handlers to return.
		connections.Wait()
		close(events)
		return err
	})

	return g.Wait()
}
