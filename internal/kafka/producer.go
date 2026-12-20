package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"task-tracker/internal/domain"
)

func (p pipeline) forward(intakeCtx, workCtx context.Context) error {
	for intakeCtx.Err() == nil {
		var sent bool
		err := p.policy.Do(workCtx, func(ctx context.Context) error {
			// При повторе из очереди может прийти уже другое событие.
			if intakeCtx.Err() != nil {
				return nil
			}
			var err error
			sent, err = p.store.ForwardOne(ctx, p.send)
			return err
		})
		if err != nil {
			return fmt.Errorf("outbox: %w", err)
		}
		if sent {
			continue
		}

		// Делаем паузу только при пустой очереди.
		select {
		case <-intakeCtx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
	return nil
}

func (p pipeline) send(ctx context.Context, event domain.Event) error {
	value, err := json.Marshal(event)
	if err != nil {
		return err
	}
	record := &kgo.Record{
		Topic: p.cfg.Topic,
		Key:   []byte(strconv.FormatInt(int64(event.TaskID), 10)),
		Value: value,
	}

	// Подтверждение может прийти уже после таймаута, поэтому у канала есть буфер.
	ack := make(chan error, 1)
	p.client.Produce(ctx, record, func(_ *kgo.Record, err error) {
		ack <- err
	})
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
