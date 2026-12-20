package worker

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sync/errgroup"
)

type Batch[T any] struct {
	handle  func(context.Context, T) error
	workers int
	timeout time.Duration
}

func NewBatch[T any](handle func(context.Context, T) error) Batch[T] {
	return Batch[T]{handle: handle, workers: 1}
}

func (b Batch[T]) WithWorkers(n int) Batch[T] {
	b.workers = n
	return b
}

func (b Batch[T]) WithTimeout(d time.Duration) Batch[T] {
	b.timeout = d
	return b
}

// Run при первой ошибке отменяет контекст и ждёт завершения всех воркеров.
func (b Batch[T]) Run(ctx context.Context, items []T) error {
	if b.workers < 1 || b.timeout < 0 || b.handle == nil {
		return errors.New("invalid batch settings")
	}
	if b.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, b.timeout)
		defer cancel()
	}

	g, workCtx := errgroup.WithContext(ctx)
	jobs := make(chan T)
	for range min(b.workers, len(items)) {
		g.Go(func() error {
			for item := range jobs {
				if err := workCtx.Err(); err != nil {
					return err
				}
				if err := b.handle(workCtx, item); err != nil {
					return err
				}
			}
			return nil
		})
	}

dispatch:
	for _, item := range items {
		select {
		case <-workCtx.Done():
			break dispatch
		case jobs <- item:
		}
	}
	close(jobs)
	if err := g.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}
