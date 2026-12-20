package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"task-tracker/internal/domain"
)

func eventRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"event_id", "task_id", "event_type", "status", "occurred_at"})
}

func TestForwardOneRequiresBrokerAck(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"sent", nil},
		{"broker failure", errors.New("broker unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo, mock := newRepo(t)
			mock.ExpectBegin()
			mock.ExpectQuery(`FROM task_outbox .*FOR UPDATE SKIP LOCKED`).
				WillReturnRows(eventRows().AddRow(13, 7, "task.created", "todo", now))
			ok, err := repo.ForwardOne(t.Context(), func(ctx context.Context, e domain.Event) error {
				require.Equal(t, domain.Event{
					ID: 13, TaskID: 7, Type: domain.EventTaskCreated, Status: domain.StatusTodo, At: now,
				}, e)
				if tt.err != nil {
					mock.ExpectRollback()
					return tt.err
				}
				// Удалять событие можно только после успешной отправки.
				mock.ExpectExec(`DELETE FROM task_outbox WHERE event_id = \$1`).
					WithArgs(13).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
				return nil
			})
			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.err == nil, ok)
		})
	}
}

func TestEmptyOutbox(t *testing.T) {
	repo, mock := newRepo(t)
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM task_outbox`).WillReturnRows(eventRows())
	mock.ExpectRollback()
	ok, err := repo.ForwardOne(t.Context(), nil)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestAppendAndReadHistory(t *testing.T) {
	repo, mock := newRepo(t)
	e := domain.Event{ID: 13, Type: domain.EventTaskStatusChanged, TaskID: 7, Status: domain.StatusDone, At: time.Now()}
	for _, affected := range []int64{1, 0} {
		mock.ExpectExec(`INSERT INTO task_history .* ON CONFLICT \(event_id\) DO NOTHING`).
			WithArgs(13, 7, "task.status_changed", "done", e.At).WillReturnResult(sqlmock.NewResult(0, affected))
		require.NoError(t, repo.AppendEvent(t.Context(), e))
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM task_history`).WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`FROM task_history WHERE task_id = \$1 ORDER BY event_id`).WithArgs(7, 1, 1).
		WillReturnRows(eventRows().AddRow(13, 7, "task.status_changed", "done", e.At))
	mock.ExpectCommit()
	events, total, err := repo.History(t.Context(), 7, domain.Page{Limit: 1, Offset: 1})
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Equal(t, []domain.Event{e}, events)
}
