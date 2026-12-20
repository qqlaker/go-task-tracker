package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"task-tracker/internal/domain"
)

type TaskRepo struct {
	db *sql.DB
}

func NewTaskRepo(db *sql.DB) *TaskRepo {
	return &TaskRepo{db: db}
}

func (r *TaskRepo) Create(ctx context.Context, t *domain.Task) error {
	// Если запись в очередь не пройдёт, создание задачи тоже откатится.
	const q = `WITH created AS (
    INSERT INTO tasks (title, description) VALUES ($1, $2)
    RETURNING id, status, created_at, updated_at
), queued AS (
    INSERT INTO task_outbox (task_id, event_type, status, occurred_at)
    SELECT id, $3, status, created_at FROM created
)
SELECT id, status, created_at, updated_at FROM created`
	return r.db.QueryRowContext(ctx, q, t.Title, t.Description, domain.EventTaskCreated).
		Scan(&t.ID, &t.Status, &t.CreatedAt, &t.UpdatedAt)
}

func (r *TaskRepo) GetByID(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	const q = `SELECT id, title, description, status, created_at, updated_at
FROM tasks WHERE id = $1`
	return scanTask(r.db.QueryRowContext(ctx, q, id), &domain.NotFoundError{Resource: "task", ID: int64(id)})
}

func scanTask(row *sql.Row, missing error) (domain.Task, error) {
	var t domain.Task
	err := row.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, missing
	}
	if err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

func (r *TaskRepo) List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error) {
	const countQ = `SELECT count(*) FROM tasks WHERE ($1 = '' OR status = $1)`
	const q = `SELECT id, title, description, status, created_at, updated_at
FROM tasks
WHERE ($1 = '' OR status = $1)
ORDER BY id
LIMIT $2 OFFSET $3`
	return readPage(ctx, r.db, countQ, q, string(f.Status), f.Page, func(rows *sql.Rows, t *domain.Task) error {
		return rows.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	})
}

func (r *TaskRepo) Update(ctx context.Context, id domain.TaskID, title, description *string) (domain.Task, error) {
	const q = `UPDATE tasks
SET title = COALESCE($1, title), description = COALESCE($2, description), updated_at = now()
WHERE id = $3
RETURNING id, title, description, status, created_at, updated_at`
	row := r.db.QueryRowContext(ctx, q, title, description, id)
	return scanTask(row, &domain.NotFoundError{Resource: "task", ID: int64(id)})
}

func (r *TaskRepo) UpdateStatus(ctx context.Context, id domain.TaskID, from, to domain.Status) (domain.Task, error) {
	// Пока сервис проверял переход, другой запрос мог изменить статус.
	const q = `WITH changed AS (
    UPDATE tasks SET status = $1, updated_at = now()
    WHERE id = $2 AND status = $3
    RETURNING id, title, description, status, created_at, updated_at
), queued AS (
    INSERT INTO task_outbox (task_id, event_type, status, occurred_at)
    SELECT id, $4, status, updated_at FROM changed
)
SELECT * FROM changed`
	row := r.db.QueryRowContext(ctx, q, to, id, from, domain.EventTaskStatusChanged)
	return scanTask(row, &domain.ConflictError{Message: "task changed during status update"})
}

func (r *TaskRepo) Delete(ctx context.Context, id domain.TaskID) error {
	const q = `DELETE FROM tasks WHERE id = $1`
	res, err := r.db.ExecContext(ctx, q, id)
	if err != nil {
		return err
	}
	return notFoundIfNoRows(res, "task", int64(id))
}

func (r *TaskRepo) AddComment(ctx context.Context, c *domain.Comment) error {
	const q = `INSERT INTO comments (task_id, author, body) VALUES ($1, $2, $3)
RETURNING id, created_at`
	err := r.db.QueryRowContext(ctx, q, c.TaskID, c.Author, c.Body).Scan(&c.ID, &c.CreatedAt)
	// Код 23503 означает, что для комментария нет задачи.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return &domain.NotFoundError{Resource: "task", ID: int64(c.TaskID)}
	}
	return err
}

func (r *TaskRepo) ListComments(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Comment, int, error) {
	const countQ = `SELECT count(*) FROM comments WHERE task_id = $1`
	const q = `SELECT id, task_id, author, body, created_at
FROM comments WHERE task_id = $1
ORDER BY id
LIMIT $2 OFFSET $3`
	return readPage(ctx, r.db, countQ, q, taskID, p, func(rows *sql.Rows, c *domain.Comment) error {
		return rows.Scan(&c.ID, &c.TaskID, &c.Author, &c.Body, &c.CreatedAt)
	})
}

// Читаем total и страницу в одной транзакции, чтобы они не разошлись при обновлении.
func readPage[T any, F string | domain.TaskID](ctx context.Context, db *sql.DB, countQ, listQ string, filter F,
	p domain.Page, scan func(*sql.Rows, *T) error) ([]T, int, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	var total int
	if err := tx.QueryRowContext(ctx, countQ, filter).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, listQ, filter, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []T{}
	for rows.Next() {
		var item T
		if err := scan(rows, &item); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *TaskRepo) DeleteComment(ctx context.Context, id domain.CommentID) error {
	const q = `DELETE FROM comments WHERE id = $1`
	res, err := r.db.ExecContext(ctx, q, id)
	if err != nil {
		return err
	}
	return notFoundIfNoRows(res, "comment", int64(id))
}

func notFoundIfNoRows(res sql.Result, resource string, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return nil
}
