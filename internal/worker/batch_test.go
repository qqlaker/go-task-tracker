package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"task-tracker/internal/domain"
)

func TestBatchLimitsParallelEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var active, completed atomic.Int32
		var seen [20]atomic.Int32
		batch := NewBatch(func(ctx context.Context, e domain.Event) error {
			active.Add(1)
			defer active.Add(-1)
			<-release
			seen[e.ID].Add(1)
			completed.Add(1)
			return nil
		}).WithWorkers(3)
		items := make([]domain.Event, len(seen))
		for i := range items {
			items[i].ID = int64(i)
		}
		done := make(chan error, 1)
		go func() { done <- batch.Run(t.Context(), items) }()
		synctest.Wait()
		require.EqualValues(t, 3, active.Load())
		close(release)
		require.NoError(t, <-done)
		require.Zero(t, active.Load())
		require.EqualValues(t, len(items), completed.Load())
		for i := range seen {
			require.EqualValues(t, 1, seen[i].Load())
		}
	})
}

func TestBatchFailureCancelsOtherHandlers(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	failure := errors.New("bad job")
	batch := NewBatch(func(ctx context.Context, job string) error {
		switch job {
		case "slow":
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		case "fail":
			<-started
			return failure
		default:
			t.Error("new job started after error")
			return nil
		}
	}).WithWorkers(2).WithTimeout(time.Second)
	require.ErrorIs(t, batch.Run(t.Context(), []string{"slow", "fail", "skip"}), failure)
	select {
	case <-stopped:
	default:
		t.Fatal("returned before slow job stopped")
	}
}

func TestBatchTimeoutAndValidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		batch := NewBatch(func(ctx context.Context, n int) error {
			calls.Add(1)
			<-ctx.Done()
			return ctx.Err()
		})
		require.NoError(t, batch.Run(t.Context(), nil))
		require.Error(t, batch.WithWorkers(0).Run(t.Context(), []int{1}))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, batch.Run(ctx, []int{1}), context.Canceled)
		require.ErrorIs(t, batch.WithTimeout(time.Second).Run(t.Context(), []int{1, 2}), context.DeadlineExceeded)
		require.EqualValues(t, 1, calls.Load())
	})
}
