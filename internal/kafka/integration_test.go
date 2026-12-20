//go:build integration

package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"golang.org/x/sync/errgroup"

	"task-tracker/internal/config"
	"task-tracker/internal/domain"
	"task-tracker/internal/repository/postgres"
)

// У каждого теста своя схема и свой счётчик event_id.
func isolatedRepo(t *testing.T, ctx context.Context, dsn string) *postgres.TaskRepo {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	name := fmt.Sprintf("tt_%d", time.Now().UnixNano())
	cfg.RuntimeParams["search_path"] = name
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { db.Close() })
	_, err = db.ExecContext(ctx, `CREATE SCHEMA `+name)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := db.ExecContext(cleanup, `DROP SCHEMA `+name+` CASCADE`)
		require.NoError(t, err)
	})
	schema, err := os.ReadFile("../../schema.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(schema))
	require.NoError(t, err)
	return postgres.NewTaskRepo(db)
}

func TestIntegrationConcurrentDuplicates(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	repo := isolatedRepo(t, ctx, config.Load().DatabaseURL)
	e := testEvent(7)
	start := make(chan struct{})
	var g errgroup.Group
	for range 16 {
		g.Go(func() error {
			<-start
			return repo.AppendEvent(ctx, e)
		})
	}
	close(start)
	require.NoError(t, g.Wait())
	events, total, err := repo.History(ctx, e.TaskID, domain.Page{Limit: 20})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, events, 1)
	require.Equal(t, e.ID, events[0].ID)
}

func isolatedTopic(t *testing.T, ctx context.Context, cfg config.Kafka) *kgo.Client {
	t.Helper()
	client, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	require.NoError(t, err)
	t.Cleanup(client.Close)
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: cfg.Topic, NumPartitions: 4, ReplicationFactor: 1}}
	result, err := create.RequestWith(ctx, client)
	require.NoError(t, err)
	require.Len(t, result.Topics, 1)
	require.NoError(t, kerr.ErrorForCode(result.Topics[0].ErrorCode))
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		groups := kmsg.NewPtrDeleteGroupsRequest()
		groups.Groups = []string{cfg.Group}
		deleted, err := groups.RequestWith(cleanup, client)
		if err != nil {
			t.Error(err)
		} else if len(deleted.Groups) != 1 {
			t.Errorf("unexpected group count: %d", len(deleted.Groups))
		} else if err := kerr.ErrorForCode(deleted.Groups[0].ErrorCode); err != nil {
			t.Errorf("delete group %s: %v", cfg.Group, err)
		}
		drop := kmsg.NewPtrDeleteTopicsRequest()
		drop.Topics = []kmsg.DeleteTopicsRequestTopic{{Topic: &cfg.Topic}}
		resp, err := drop.RequestWith(cleanup, client)
		require.NoError(t, err)
		require.NoError(t, kerr.ErrorForCode(resp.Topics[0].ErrorCode))
	})
	return client
}

// Топик пустой в начале теста, поэтому сумма смещений даёт число подтверждённых сообщений.
func committed(ctx context.Context, admin *kgo.Client, group string) (int64, error) {
	req := kmsg.NewPtrOffsetFetchRequest()
	g := kmsg.NewOffsetFetchRequestGroup()
	g.Group = group
	req.Groups = []kmsg.OffsetFetchRequestGroup{g}
	resp, err := req.RequestWith(ctx, admin)
	if err != nil {
		return 0, err
	}
	if len(resp.Groups) != 1 {
		return 0, fmt.Errorf("unexpected group count: %d", len(resp.Groups))
	}
	if err := kerr.ErrorForCode(resp.Groups[0].ErrorCode); err != nil {
		return 0, err
	}
	var sum int64
	for _, topic := range resp.Groups[0].Topics {
		for _, part := range topic.Partitions {
			if err := kerr.ErrorForCode(part.ErrorCode); err != nil {
				return 0, err
			}
			sum += max(0, part.Offset)
		}
	}
	return sum, nil
}

type observedStore struct {
	*postgres.TaskRepo
	writes     atomic.Int64
	afterWrite func(context.Context) error
}

func (s *observedStore) AppendEvent(ctx context.Context, e domain.Event) error {
	if err := s.TaskRepo.AppendEvent(ctx, e); err != nil {
		return err
	}
	s.writes.Add(1)
	if s.afterWrite != nil {
		return s.afterWrite(ctx)
	}
	return nil
}

func groupSize(ctx context.Context, admin *kgo.Client, group string) int {
	describe := kmsg.NewPtrDescribeGroupsRequest()
	describe.Groups = []string{group}
	resp, err := describe.RequestWith(ctx, admin)
	if err != nil || len(resp.Groups) != 1 || resp.Groups[0].ErrorCode != 0 {
		return -1
	}
	g := resp.Groups[0]
	if g.State != "Stable" && g.State != "Empty" {
		return -1
	}
	return len(g.Members)
}

func TestIntegrationGroupRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cfg := config.Load()
	cfg.Kafka.Topic = fmt.Sprintf("tt-%d", time.Now().UnixNano())
	cfg.Kafka.Group = cfg.Kafka.Topic
	cfg.Kafka.Workers, cfg.Kafka.BatchSize = 4, 16
	repo := isolatedRepo(t, ctx, cfg.DatabaseURL)
	admin := isolatedTopic(t, ctx, cfg.Kafka)

	task := domain.Task{Title: "Check delivery"}
	require.NoError(t, repo.Create(ctx, &task))
	// Kafka получила событие, но подтверждение потерялось.
	lost := errors.New("lost acknowledgement")
	producer := pipeline{client: admin, cfg: cfg.Kafka}
	var created domain.Event
	_, err := repo.ForwardOne(ctx, func(ctx context.Context, e domain.Event) error {
		created = e
		if err := producer.send(ctx, e); err != nil {
			return err
		}
		return lost
	})
	require.ErrorIs(t, err, lost)

	// Останавливаем воркер между записью в БД и подтверждением сообщения в Kafka.
	firstCtx, halt := context.WithCancel(ctx)
	defer halt()
	short := cfg
	short.ShutdownTimeout = 100 * time.Millisecond
	first := &observedStore{TaskRepo: repo, afterWrite: func(call context.Context) error {
		halt()
		<-call.Done()
		return call.Err()
	}}
	require.ErrorIs(t, Run(firstCtx, short, first, slog.Default()), context.Canceled)
	// Воркер должен выйти из группы до истечения таймаута сессии.
	require.Eventually(t, func() bool {
		return groupSize(ctx, admin, cfg.Kafka.Group) == 0
	}, 3*time.Second, 100*time.Millisecond)
	sum, err := committed(ctx, admin, cfg.Kafka.Group)
	require.NoError(t, err)
	require.Zero(t, sum)
	require.Positive(t, first.writes.Load())

	intake, stop := context.WithCancel(ctx)
	var workers errgroup.Group
	defer func() {
		stop()
		require.NoError(t, workers.Wait())
	}()
	stores := []*observedStore{{TaskRepo: repo}, {TaskRepo: repo}}
	for _, store := range stores {
		workers.Go(func() error { return Run(intake, cfg, store, slog.Default()) })
	}
	require.Eventually(t, func() bool {
		return groupSize(ctx, admin, cfg.Kafka.Group) == 2
	}, 15*time.Second, 100*time.Millisecond)

	// Отправляем копии во все разделы, чтобы их получили оба воркера.
	value, err := json.Marshal(created)
	require.NoError(t, err)
	var copies []*kgo.Record
	for i := range 32 {
		copies = append(copies, &kgo.Record{Topic: cfg.Kafka.Topic, Partition: int32(i % 4), Value: value})
	}
	require.NoError(t, admin.ProduceSync(ctx, copies...).FirstErr())
	statuses := []domain.Status{
		domain.StatusTodo,
		domain.StatusInProgress,
		domain.StatusTodo,
		domain.StatusInProgress,
		domain.StatusDone,
	}
	for i := 1; i < len(statuses); i++ {
		_, err := repo.UpdateStatus(ctx, task.ID, statuses[i-1], statuses[i])
		require.NoError(t, err)
	}
	want := int64(len(copies) + len(statuses) + 1) // Первое событие отправили дважды.
	require.Eventually(t, func() bool {
		offsets, err := committed(ctx, admin, cfg.Kafka.Group)
		return err == nil && offsets == want
	}, 15*time.Second, 100*time.Millisecond)
	for _, store := range stores {
		require.Positive(t, store.writes.Load())
	}
	events, total, err := repo.History(ctx, task.ID, domain.Page{Limit: 20})
	require.NoError(t, err)
	require.Equal(t, len(statuses), total)
	require.Len(t, events, total)
	require.Equal(t, created.ID, events[0].ID)
	for i, event := range events {
		require.Equal(t, statuses[i], event.Status)
	}
	t.Logf("consumer calls: %d + %d; committed: %d; history rows: %d",
		stores[0].writes.Load(), stores[1].writes.Load(), want, total)
}
