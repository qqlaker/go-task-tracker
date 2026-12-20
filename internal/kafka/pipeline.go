package kafka

import (
	"context"
	"database/sql/driver"
	"errors"
	"log/slog"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"golang.org/x/sync/errgroup"

	"task-tracker/internal/config"
	"task-tracker/internal/domain"
	"task-tracker/internal/retry"
)

type Store interface {
	ForwardOne(context.Context, func(context.Context, domain.Event) error) (bool, error)
	AppendEvent(context.Context, domain.Event) error
}

type broker interface {
	Produce(context.Context, *kgo.Record, func(*kgo.Record, error))
	PollRecords(context.Context, int) kgo.Fetches
	CommitRecords(context.Context, ...*kgo.Record) error
	AllowRebalance()
}

type pipeline struct {
	client broker
	store  Store
	cfg    config.Kafka
	policy retry.Policy
}

func newClient(ctx context.Context, cfg config.Kafka, log *slog.Logger) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.WithContext(ctx),
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.DialTimeout(2*time.Second),
		kgo.RequestTimeoutOverhead(2*time.Second),
		kgo.RequestRetries(2),
		kgo.RetryTimeout(3*time.Second),

		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordRetries(1),
		kgo.ProduceRequestTimeout(time.Second),
		kgo.RecordDeliveryTimeout(3*time.Second),

		kgo.ConsumerGroup(cfg.Group),
		kgo.ConsumeTopics(cfg.Topic),
		kgo.SessionTimeout(10*time.Second),
		kgo.RebalanceTimeout(90*time.Second),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.FetchMaxWait(500*time.Millisecond),
		kgo.OnPartitionsAssigned(func(_ context.Context, c *kgo.Client, partitions map[string][]int32) {
			member, _ := c.GroupMetadata()
			log.Info("partitions assigned", "group", cfg.Group, "member", member, "partitions", partitions)
		}),
	)
}

func Run(ctx context.Context, cfg config.Config, store Store, log *slog.Logger) error {
	// После сигнала остановки даём уже начатым запросам завершиться.
	base := context.WithoutCancel(ctx)
	workCtx, cancelWork := context.WithCancel(base)
	defer cancelWork()

	// Соединение понадобится для выхода из группы, даже если workCtx уже отменён.
	kafkaCtx, disconnect := context.WithCancel(base)
	defer disconnect()
	client, err := newClient(kafkaCtx, cfg.Kafka, log)
	if err != nil {
		return err
	}

	p := pipeline{
		client: client,
		store:  store,
		cfg:    cfg.Kafka,
		policy: eventPolicy(),
	}
	g, intakeCtx := errgroup.WithContext(ctx)
	g.Go(func() error { return p.forward(intakeCtx, workCtx) })
	g.Go(func() error { return p.consume(intakeCtx, workCtx) })

	<-intakeCtx.Done()
	timer := time.AfterFunc(cfg.ShutdownTimeout, cancelWork)
	defer timer.Stop()
	err = g.Wait()

	closeTimer := time.AfterFunc(2*time.Second, disconnect)
	defer closeTimer.Stop()
	client.CloseAllowingRebalance()
	return err
}

func eventPolicy() retry.Policy {
	return retry.New(transient,
		retry.WithAttempts(4),
		retry.WithBackoff(100*time.Millisecond, 300*time.Millisecond),
		retry.WithAttemptTimeout(3*time.Second),
	)
}

func transient(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "08000", "08003", "08006": // потеря соединения
			return true
		case "40001", "40P01", "55P03": // конфликт транзакций или блокировка
			return true
		case "53300", "57P01", "57P02", "57P03": // нет свободных подключений или БД перезапускается
			return true
		}
		return false
	}
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, kgo.ErrRecordTimeout) {
		return true
	}
	return kerr.IsRetriable(err) || kgo.IsRetryableBrokerErr(err) || errors.Is(err, kgo.ErrRecordRetries)
}
