package retry

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

type Policy struct {
	temporary func(error) bool
	attempts  int
	initial   time.Duration
	maximum   time.Duration
	timeout   time.Duration
}

type Option func(*Policy)

func WithAttempts(n int) Option {
	return func(p *Policy) { p.attempts = n }
}

func WithBackoff(initial, maximum time.Duration) Option {
	return func(p *Policy) {
		p.initial = initial
		p.maximum = maximum
	}
}

func WithAttemptTimeout(timeout time.Duration) Option {
	return func(p *Policy) { p.timeout = timeout }
}

func New(temporary func(error) bool, options ...Option) Policy {
	p := Policy{
		temporary: temporary,
		attempts:  3,
		timeout:   3 * time.Second,
		initial:   100 * time.Millisecond,
		maximum:   time.Second,
	}
	for _, apply := range options {
		apply(&p)
	}
	return p
}

func (p Policy) Do(ctx context.Context, op func(context.Context) error) error {
	if p.attempts < 1 || p.initial <= 0 || p.maximum < p.initial || p.timeout <= 0 || p.temporary == nil {
		return errors.New("invalid retry settings")
	}
	delay := p.initial
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
		err := op(attemptCtx)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !p.temporary(err) || attempt == p.attempts {
			return fmt.Errorf("operation failed after %d attempt(s): %w", attempt, err)
		}

		// Ждём от 50 до 100% задержки, чтобы воркеры не повторяли запросы одновременно.
		wait := delay - rand.N(delay/2+1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}

		if delay > p.maximum/2 {
			delay = p.maximum
		} else {
			delay *= 2
		}
	}
}
