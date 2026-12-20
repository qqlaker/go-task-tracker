package kafka

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"task-tracker/internal/config"
	"task-tracker/internal/domain"
	"task-tracker/internal/worker"
)

type testStore struct {
	save    func(context.Context, domain.Event) error
	forward func(context.Context, func(context.Context, domain.Event) error) (bool, error)
}

func (s testStore) AppendEvent(ctx context.Context, e domain.Event) error {
	return s.save(ctx, e)
}

func (s testStore) ForwardOne(ctx context.Context, send func(context.Context, domain.Event) error) (bool, error) {
	return s.forward(ctx, send)
}

type testBroker struct {
	fetches     kgo.Fetches
	polls       int
	pollLimit   int
	rebalances  int
	commits     int
	committed   []*kgo.Record
	commitError error
	produce     func(*kgo.Record, func(*kgo.Record, error))
}

func (b *testBroker) Produce(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
	b.produce(r, ack)
}

func (b *testBroker) PollRecords(ctx context.Context, limit int) kgo.Fetches {
	b.polls++
	b.pollLimit = limit
	if b.polls > 1 {
		return kgo.NewErrFetch(errors.New("unexpected poll"))
	}
	return b.fetches
}

func (b *testBroker) CommitRecords(ctx context.Context, records ...*kgo.Record) error {
	b.commits++
	if b.commitError == nil {
		b.committed = records
	}
	return b.commitError
}

func (b *testBroker) AllowRebalance() { b.rebalances++ }

func testEvent(id int64) domain.Event {
	return domain.Event{
		ID:     id,
		TaskID: 7,
		Type:   domain.EventTaskCreated,
		Status: domain.StatusTodo,
		At:     time.Unix(1, 0).UTC(),
	}
}

func records(t testing.TB, count int) []*kgo.Record {
	t.Helper()
	items := make([]*kgo.Record, count)
	for i := range items {
		value, err := json.Marshal(testEvent(int64(i + 1)))
		require.NoError(t, err)
		items[i] = &kgo.Record{Topic: "test", Partition: 2, Offset: int64(i), Value: value}
	}
	return items
}

func fetched(items []*kgo.Record) kgo.Fetches {
	partition := kgo.FetchPartition{Records: items}
	topic := kgo.FetchTopic{Partitions: []kgo.FetchPartition{partition}}
	return kgo.Fetches{{Topics: []kgo.FetchTopic{topic}}}
}

func TestCommitWaitsForEarlierOffsetEvenDuringShutdown(t *testing.T) {
	for _, failure := range []error{nil, errors.New("write rejected")} {
		synctest.Test(t, func(t *testing.T) {
			items := records(t, 2)
			client := &testBroker{fetches: fetched(items)}
			intake, stop := context.WithCancel(t.Context())
			release := make(chan struct{})
			store := testStore{save: func(ctx context.Context, e domain.Event) error {
				if e.ID == 1 {
					<-release
					return failure
				}
				stop() // Второе сообщение обработалось раньше первого.
				return nil
			}}
			p := pipeline{client, store, config.Kafka{Workers: 2, BatchSize: 2}, eventPolicy()}
			done := make(chan error, 1)
			go func() { done <- p.consume(intake, t.Context()) }()
			synctest.Wait()
			require.ErrorIs(t, intake.Err(), context.Canceled)
			require.Zero(t, client.commits)
			require.Zero(t, client.rebalances)
			close(release)
			require.ErrorIs(t, <-done, failure)
			require.Equal(t, 1, client.rebalances)
			require.Equal(t, 1, client.polls)
			if failure == nil {
				require.Equal(t, items, client.committed)
			} else {
				require.Zero(t, client.commits)
			}
		})
	}
}

func TestConsumerStopsAtInvalidRecord(t *testing.T) {
	invalid := []string{
		"{",
		"{}",
		`{"event_id":1,"task_id":7,"type":"other","status":"todo","occurred_at":"2026-01-01T00:00:00Z"}`,
	}
	for _, value := range invalid {
		items := records(t, 2)
		items[0].Value = []byte(value)
		client := &testBroker{fetches: fetched(items)}
		p := pipeline{client, testStore{}, config.Kafka{Workers: 1, BatchSize: 2}, eventPolicy()}
		require.ErrorContains(t, p.consume(t.Context(), t.Context()), "test/2/0")
		require.Equal(t, 1, client.polls)
		require.Zero(t, client.commits)
		require.Equal(t, 1, client.rebalances)
	}
}

func TestLargeFetchMakesProgressWithOneSlowWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		items := records(t, 1024)
		client := &testBroker{fetches: fetched(items)}
		saved := 0
		store := testStore{save: func(ctx context.Context, e domain.Event) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(24 * time.Millisecond):
				saved++
				return nil
			}
		}}
		p := pipeline{client, store, config.Kafka{Workers: 1, BatchSize: len(items)}, eventPolicy()}
		require.NoError(t, p.process(t.Context(), client.fetches))
		require.Equal(t, len(items), saved)
		require.Equal(t, len(items), client.commits)
		require.Equal(t, items[len(items)-1:], client.committed)
	})
}

func TestOnlySuccessfulChunksAdvanceOffsets(t *testing.T) {
	items := records(t, 4)
	client := &testBroker{fetches: fetched(items)}
	failure := errors.New("write rejected")
	store := testStore{save: func(ctx context.Context, e domain.Event) error {
		if e.ID == 3 {
			return failure
		}
		return nil
	}}
	p := pipeline{client, store, config.Kafka{Workers: 2, BatchSize: 1024}, eventPolicy()}
	require.ErrorIs(t, p.consume(t.Context(), t.Context()), failure)
	require.Equal(t, 4, client.pollLimit)
	require.Equal(t, 1, client.polls)
	require.Equal(t, 1, client.commits)
	require.Equal(t, items[:2], client.committed)
}

func TestTemporaryStoreErrorThenCommitFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &testBroker{fetches: fetched(records(t, 1)), commitError: kerr.RequestTimedOut}
		saves := 0
		store := testStore{save: func(ctx context.Context, e domain.Event) error {
			saves++
			if saves == 1 {
				return &pgconn.PgError{Code: "40001"}
			}
			return nil
		}}
		p := pipeline{client, store, config.Kafka{Workers: 1, BatchSize: 1}, eventPolicy()}
		require.ErrorIs(t, p.consume(t.Context(), t.Context()), kerr.RequestTimedOut)
		require.Equal(t, 2, saves)
		require.Equal(t, 4, client.commits)
		require.Equal(t, 1, client.polls)
		require.Empty(t, client.committed)
	})
}

func TestProducerRetriesWithSameEventID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		intake, stop := context.WithCancel(t.Context())
		var attempts int
		client := &testBroker{produce: func(r *kgo.Record, ack func(*kgo.Record, error)) {
			require.Equal(t, "events", r.Topic)
			require.Equal(t, "7", string(r.Key))
			var e domain.Event
			require.NoError(t, json.Unmarshal(r.Value, &e))
			require.Equal(t, testEvent(9), e)
			attempts++
			switch attempts {
			case 1:
				return // Нет ответа от Kafka, ждём таймаута.
			case 2:
				ack(r, kerr.NotLeaderForPartition)
			default:
				ack(r, nil)
				stop()
			}
		}}
		store := testStore{forward: func(ctx context.Context, send func(context.Context, domain.Event) error) (bool, error) {
			err := send(ctx, testEvent(9))
			return err == nil, err
		}}
		p := pipeline{client, store, config.Kafka{Topic: "events"}, eventPolicy()}
		require.NoError(t, p.forward(intake, t.Context()))
		require.Equal(t, 3, attempts)
	})
}

func TestPermanentErrors(t *testing.T) {
	for _, err := range []error{kerr.TopicAuthorizationFailed, &pgconn.PgError{Code: "23505"}, context.Canceled} {
		require.False(t, transient(fmt.Errorf("wrapped: %w", err)), "error: %v", err)
	}
}

func TestTemporaryErrors(t *testing.T) {
	for _, err := range []error{
		driver.ErrBadConn,
		&pgconn.PgError{Code: "08006"},
		&pgconn.PgError{Code: "40P01"},
		&pgconn.PgError{Code: "53300"},
		context.DeadlineExceeded,
		kgo.ErrRecordTimeout,
		kerr.NotLeaderForPartition,
	} {
		require.True(t, transient(fmt.Errorf("wrapped: %w", err)), "error: %v", err)
	}
}

func TestStopDuringBackoffPreventsAnotherOutboxClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		intake, stop := context.WithCancel(t.Context())
		time.AfterFunc(time.Millisecond, stop)
		claims := 0
		store := testStore{forward: func(context.Context, func(context.Context, domain.Event) error) (bool, error) {
			claims++
			return false, kerr.RequestTimedOut
		}}
		p := pipeline{store: store, policy: eventPolicy()}
		require.NoError(t, p.forward(intake, t.Context()))
		require.Equal(t, 1, claims)
	})
}

func TestWorkerShutdownCancelsBlockedForward(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	store := testStore{forward: func(ctx context.Context, _ func(context.Context, domain.Event) error) (bool, error) {
		stop()
		<-ctx.Done()
		return false, ctx.Err()
	}}
	cfg := config.Config{
		ShutdownTimeout: 10 * time.Millisecond,
		Kafka:           config.Kafka{Brokers: []string{"127.0.0.1:1"}, Topic: "test", Group: "test", Workers: 1, BatchSize: 1},
	}
	require.ErrorIs(t, Run(ctx, cfg, store, slog.Default()), context.Canceled)
}

// Одна операция — обработка 64 сообщений без запросов к Kafka и PostgreSQL.
func BenchmarkEventBatch(b *testing.B) {
	items := records(b, 64)
	store := testStore{save: func(context.Context, domain.Event) error { return nil }}
	p := pipeline{store: store, policy: eventPolicy()}
	batch := worker.NewBatch(p.apply).WithWorkers(4).WithTimeout(20 * time.Second)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if err := batch.Run(ctx, items); err != nil {
			b.Fatal(err)
		}
	}
}
