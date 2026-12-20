package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"task-tracker/internal/domain"
	"task-tracker/internal/worker"
)

func (p pipeline) consume(intakeCtx, workCtx context.Context) error {
	// Берём до двух пакетов, чтобы успеть записать их до ребалансировки группы.
	limit := min(p.cfg.BatchSize, 2*p.cfg.Workers)
	for intakeCtx.Err() == nil {
		pollCtx, cancel := context.WithTimeout(intakeCtx, time.Second)
		fetches := p.client.PollRecords(pollCtx, limit)
		idle := fetches.Empty() && pollCtx.Err() == context.DeadlineExceeded &&
			fetches.Err0() == context.DeadlineExceeded
		cancel()

		if intakeCtx.Err() != nil || idle {
			p.client.AllowRebalance()
			continue
		}
		err := p.process(workCtx, fetches)
		p.client.AllowRebalance()
		if err != nil {
			return err
		}
	}
	return nil
}

func (p pipeline) process(ctx context.Context, fetches kgo.Fetches) error {
	if err := fetches.Err(); err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	workers := p.cfg.Workers
	if workers < 1 {
		return errors.New("event workers must be positive")
	}

	batch := worker.NewBatch(p.apply).WithWorkers(workers).WithTimeout(20 * time.Second)
	for chunk := range slices.Chunk(fetches.Records(), workers) {
		if err := batch.Run(ctx, chunk); err != nil {
			return fmt.Errorf("task history: %w", err)
		}

		// Kafka продолжит с позиции после последнего сообщения в разделе.
		// Поэтому сначала ждём, пока запишутся и все предыдущие.
		err := p.policy.Do(ctx, func(ctx context.Context) error {
			return p.client.CommitRecords(ctx, chunk...)
		})
		if err != nil {
			return fmt.Errorf("commit offsets: %w", err)
		}
	}
	return nil
}

func (p pipeline) apply(ctx context.Context, record *kgo.Record) error {
	var event domain.Event
	if err := json.Unmarshal(record.Value, &event); err != nil || !event.Valid() {
		return fmt.Errorf("invalid event at %s/%d/%d", record.Topic, record.Partition, record.Offset)
	}
	err := p.policy.Do(ctx, func(ctx context.Context) error {
		return p.store.AppendEvent(ctx, event)
	})
	if err != nil {
		return fmt.Errorf("event %d: %w", event.ID, err)
	}
	return nil
}
