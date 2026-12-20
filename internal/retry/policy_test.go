package retry

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

var temporary = errors.New("temporary")

func isTemporary(err error) bool { return errors.Is(err, temporary) }

func TestExponentialDelayWithJitterAndLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New(isTemporary, WithAttempts(6), WithBackoff(time.Second, 5*time.Second))
		var calls []time.Time
		err := p.Do(t.Context(), func(ctx context.Context) error {
			calls = append(calls, time.Now())
			return temporary
		})
		require.ErrorIs(t, err, temporary)
		require.ErrorContains(t, err, "6 attempt")
		require.Len(t, calls, 6)
		for i, seconds := range []time.Duration{1, 2, 4, 5, 5} {
			bound := seconds * time.Second
			delay := calls[i+1].Sub(calls[i])
			require.GreaterOrEqual(t, delay, bound/2)
			require.LessOrEqual(t, delay, bound)
		}
	})
}

func TestStopsOnSuccessOrPermanentFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, final := range []error{nil, errors.New("bad input")} {
			calls := 0
			err := New(isTemporary).Do(t.Context(), func(ctx context.Context) error {
				calls++
				if calls == 1 {
					return temporary
				}
				return final
			})
			require.ErrorIs(t, err, final)
			require.Equal(t, 2, calls)
		}
	})
}

func TestAttemptTimeoutAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		p := New(isTemporary, WithAttemptTimeout(2*time.Second))
		err := p.Do(t.Context(), func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 2*time.Second, time.Since(start))

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Millisecond, cancel)
		calls := 0
		op := func(context.Context) error { calls++; return temporary }
		require.ErrorIs(t, p.Do(ctx, op), context.Canceled)
		require.ErrorIs(t, p.Do(ctx, op), context.Canceled)
		require.Equal(t, 1, calls)
		require.Error(t, New(isTemporary, WithAttempts(0)).Do(t.Context(), op))
		require.Equal(t, 1, calls)
	})
}
