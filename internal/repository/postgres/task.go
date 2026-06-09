package postgres

import (
	"context"
	"database/sql"
	"errors"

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
	var t domain.Task
	err := r.db.QueryRowContext(ctx, q, id).
		Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, &domain.NotFoundError{Resource: "task", ID: int64(id)}
	}
	if err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

func (r *TaskRepo) List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error) {
	const countQ = `SELECT count(*) FROM tasks WHERE ($1 = '' OR status = $1)`
	var total int
	if err := r.db.QueryRowContext(ctx, countQ, string(f.Status)).Scan(&total); err != nil {
		return nil, 0, err
	}

	const q = `SELECT id, title, description, status, created_at, updated_at
FROM tasks
WHERE ($1 = '' OR status = $1)
ORDER BY id
LIMIT $2 OFFSET $3`
	rows, err := r.db.QueryContext(ctx, q, string(f.Status), f.Page.Limit, f.Page.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	tasks := []domain.Task{}
	for rows.Next() {
		var t domain.Task
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, 0, err
		}
		tasks = append(tasks, t)
	}
	return tasks, total, rows.Err()
}

func (r *TaskRepo) Update(ctx context.Context, t *domain.Task) error {
	const q = `UPDATE tasks SET title = $1, description = $2, updated_at = now()
WHERE id = $3
RETURNING updated_at`
	err := r.db.QueryRowContext(ctx, q, t.Title, t.Description, t.ID).Scan(&t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &domain.NotFoundError{Resource: "task", ID: int64(t.ID)}
	}
	return err
}

func (r *TaskRepo) UpdateStatus(ctx context.Context, id domain.TaskID, s domain.Status) error {
	const q = `UPDATE tasks SET status = $1, updated_at = now() WHERE id = $2`
	res, err := r.db.ExecContext(ctx, q, string(s), id)
	if err != nil {
		return err
	}
	return notFoundIfNoRows(res, "task", int64(id))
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
	return r.db.QueryRowContext(ctx, q, c.TaskID, c.Author, c.Body).Scan(&c.ID, &c.CreatedAt)
}

func (r *TaskRepo) ListComments(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Comment, int, error) {
	const countQ = `SELECT count(*) FROM comments WHERE task_id = $1`
	var total int
	if err := r.db.QueryRowContext(ctx, countQ, taskID).Scan(&total); err != nil {
		return nil, 0, err
	}

	const q = `SELECT id, task_id, author, body, created_at
FROM comments WHERE task_id = $1
ORDER BY id
LIMIT $2 OFFSET $3`
	rows, err := r.db.QueryContext(ctx, q, taskID, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	comments := []domain.Comment{}
	for rows.Next() {
		var c domain.Comment
		if err := rows.Scan(&c.ID, &c.TaskID, &c.Author, &c.Body, &c.CreatedAt); err != nil {
			return nil, 0, err
		}
		comments = append(comments, c)
	}
	return comments, total, rows.Err()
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
