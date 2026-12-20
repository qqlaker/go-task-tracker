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
	const q = `INSERT INTO tasks (title, description) VALUES ($1, $2)
RETURNING id, status, created_at, updated_at`
	return r.db.QueryRowContext(ctx, q, t.Title, t.Description).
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
	// Only apply the transition if the status checked by the service is still current.
	const q = `UPDATE tasks SET status = $1, updated_at = now()
WHERE id = $2 AND status = $3
RETURNING id, title, description, status, created_at, updated_at`
	row := r.db.QueryRowContext(ctx, q, to, id, from)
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
	// The foreign key checks task existence at the time of insertion.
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

// Count and page must see the same snapshot, including when the page is empty.
func readPage[T any](ctx context.Context, db *sql.DB, countQ, listQ string, filter any,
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
