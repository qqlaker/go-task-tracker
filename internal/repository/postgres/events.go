package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"task-tracker/internal/domain"
)

// ForwardOne блокирует одну строку очереди до подтверждения отправки.
// Если транзакция откатится, событие уйдёт повторно с тем же ID.
func (r *TaskRepo) ForwardOne(ctx context.Context, send func(context.Context, domain.Event) error) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	const next = `SELECT event_id, task_id, event_type, status, occurred_at
FROM task_outbox ORDER BY event_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	var e domain.Event
	err = tx.QueryRowContext(ctx, next).Scan(&e.ID, &e.TaskID, &e.Type, &e.Status, &e.At)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := send(ctx, e); err != nil {
		return false, fmt.Errorf("publish event %d: %w", e.ID, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_outbox WHERE event_id = $1`, e.ID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Уникальный event_id защищает от дублей, даже если два воркера пишут одновременно.
func (r *TaskRepo) AppendEvent(ctx context.Context, e domain.Event) error {
	const q = `INSERT INTO task_history (event_id, task_id, event_type, status, occurred_at)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT (event_id) DO NOTHING`
	_, err := r.db.ExecContext(ctx, q, e.ID, e.TaskID, e.Type, e.Status, e.At)
	return err
}

func (r *TaskRepo) History(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Event, int, error) {
	const countQ = `SELECT count(*) FROM task_history WHERE task_id = $1`
	const listQ = `SELECT event_id, task_id, event_type, status, occurred_at
FROM task_history WHERE task_id = $1 ORDER BY event_id LIMIT $2 OFFSET $3`
	return readPage(ctx, r.db, countQ, listQ, taskID, p, func(rows *sql.Rows, e *domain.Event) error {
		return rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Status, &e.At)
	})
}
